using Microsoft.UI;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using QuickAnswer.App.Interop;
using QuickAnswer.Core.Models;
using static QuickAnswer.App.Interop.NativeMethods;

namespace QuickAnswer.App.Views;

/// <summary>
/// 小型答案悬浮窗。默认停靠屏幕右下角，可拖动，双击收起成一条。
/// 尺寸刻意做小（232×136）：悬浮窗越大，挡住题目本身的概率越高。
/// </summary>
public sealed partial class OverlayWindow : Window
{
    private const int BaseWidth = 232;
    private const int BaseHeight = 136;
    private const int BaseCompactHeight = 44;

    private bool _compact;
    private bool _ready;
    private double _opacity = 0.30;

    private double UiScale => Math.Clamp(App.Config.OverlayScale, 0.7, 1.6);
    private int FullWidth => Math.Clamp((int)Math.Round(BaseWidth * UiScale), 176, 460);
    private int FullHeight => Math.Clamp((int)Math.Round(BaseHeight * UiScale), 104, 300);
    private int CompactHeight => Math.Clamp((int)Math.Round(BaseCompactHeight * UiScale), 34, 96);
    private double LetterFontSize => Math.Clamp(App.Config.OverlayFontSize, 20, 120);
    private double BodyFontSize => Math.Max(9.0, 12.0 * (LetterFontSize / 54.0));

    /// <summary>最近一次成功的答案。进度态结束后要能原样恢复。</summary>
    private AnswerResult? _lastResult;

    public OverlayWindow()
    {
        InitializeComponent();

        Title = "QuickAnswer";
        ExtendsContentIntoTitleBar = true;
        SetTitleBar(DragBar);

        WindowHelper.MakeOverlay(this);
        WindowHelper.HideFromSwitcher(this);
        WindowHelper.EnableTransparency(this);
        WindowHelper.SuppressEraseBackground(this);
        ApplyCorner();

        PlaceInitial();
        SetOpacity(App.Config.OverlayOpacity);
        WindowHelper.EnableClickThrough(this, () => App.Config.ClickThrough);

        Root.DoubleTapped += OnDoubleTapped;
        Activated += OnFirstActivated;
    }

    private void OnFirstActivated(object sender, WindowActivatedEventArgs args)
    {
        if (_ready)
            return;
        _ready = true;

        if (App.Config.ProtectFromCapture)
            WindowHelper.ProtectFromCapture(this);
    }

    private void ApplyCorner()
    {
        try
        {
            int pref = DWMWCP_ROUND;
            DwmSetWindowAttribute(WindowHelper.Hwnd(this), DWMWA_WINDOW_CORNER_PREFERENCE, ref pref, sizeof(int));
        }
        catch
        {
        }
    }

    /// <summary>上次拖到的位置还在屏幕里就沿用，否则停回右下角。</summary>
    private void PlaceInitial()
    {
        try
        {
            if (App.Config.OverlayLeft >= 0 && App.Config.OverlayTop >= 0)
            {
                WindowHelper.MoveTo(this, App.Config.OverlayLeft, App.Config.OverlayTop, FullWidth, FullHeight);
                return;
            }
        }
        catch
        {
        }

        PlaceBottomRight();
    }

    /// <summary>设置页「复位」用：丢掉记忆位置，停回右下角。</summary>
    public void ResetPosition()
    {
        App.Config.OverlayLeft = -1;
        App.Config.OverlayTop = -1;
        PlaceBottomRight();
    }

    private void PlaceBottomRight()
    {
        try
        {
            // WorkArea 是物理像素，FullWidth 是设计稿里的逻辑像素，两者不能直接相减，
            // 否则 150% 缩放下悬浮窗会跑到屏幕外面去。
            var work = WindowHelper.WorkArea(this);
            int w = WindowHelper.ToPhysical(this, FullWidth);
            int h = WindowHelper.ToPhysical(this, FullHeight);
            int margin = WindowHelper.ToPhysical(this, 16);

            int left = work.X + work.Width - w - margin;
            int top = work.Y + work.Height - h - margin;

            WindowHelper.MoveTo(this, left, top, FullWidth, FullHeight);
        }
        catch
        {
        }
    }

    public void SetOpacity(double opacity)
    {
        // 0 是合法值：等于「不要背景色」，只留文字
        _opacity = Math.Clamp(opacity, 0, 1.0);
        ApplyBackground();
    }

    private void ApplyBackground()
    {
        // 只调背景 alpha，文字保持不透明 —— 否则题看不清，答案也看不清
        byte alpha = (byte)Math.Round(255 * Math.Clamp(_opacity, 0, 0.95));

        if (alpha == 0)
            Root.Background = null;          // 0 = 不要背景色
        else
            Root.Background = new SolidColorBrush(Windows.UI.Color.FromArgb(alpha, 30, 36, 48));
    }

    public void Render(AnswerResult result)
    {
        _lastResult = result;
        RestoreChrome();

        // 上一次可能被「进度态收场」或关闭按钮藏掉了，出答案时要重新露出来
        if (!AppWindow.IsVisible)
            WindowHelper.ShowNoActivate(this);

        bool choiceLike = result.TargetOptions.Count > 0 || result.Letter.Length > 0;

        SourceLabel.Text = result.Source.Length > 0 ? result.Source : "—";
        Dot.Fill = new SolidColorBrush(result.Source switch
        {
            "题库" => Windows.UI.Color.FromArgb(255, 74, 222, 128),
            "题库·待核验" => Windows.UI.Color.FromArgb(255, 251, 191, 36),
            _ => Windows.UI.Color.FromArgb(255, 96, 165, 250),
        });

        if (choiceLike && result.Letter.Length > 0)
        {
            ChoicePanel.Visibility = Visibility.Visible;
            TextScroller.Visibility = Visibility.Collapsed;

            BigLetter.Text = result.Letter;
            // 多选答案（"A,C"）用略小字号，避免超出窗口宽度
            BigLetter.FontSize = result.Letter.Length > 1
                ? Math.Max(18, LetterFontSize * 0.63)
                : LetterFontSize;

            // 字母下面是屏幕上真实的那条选项文本，字母和内容始终跟着本地题目走。
            ChoiceText.Text = result.Text;
            ChoiceText.FontSize = Math.Max(9, BodyFontSize * 0.9);
            ChoiceText.Visibility = _compact || string.IsNullOrWhiteSpace(result.Text)
                ? Visibility.Collapsed
                : Visibility.Visible;
        }
        else
        {
            ChoicePanel.Visibility = Visibility.Collapsed;
            TextScroller.Visibility = Visibility.Visible;
            BodyText.Text = string.IsNullOrWhiteSpace(result.Text) ? result.Detail : result.Text;
            BodyText.FontSize = BodyFontSize;
            BodyText.Visibility = _compact ? Visibility.Collapsed : Visibility.Visible;
        }

        DetailLabel.Visibility = _compact ? Visibility.Collapsed : Visibility.Visible;
        DetailLabel.Text = result.LowConfidence
            ? result.Detail + " · 低置信"
            : result.Detail;

        ApplyAppearance();
        SetOpacity(App.Config.OverlayOpacity);
        App.Config.OverlayLeft = (int)AppWindow.Position.X;
        App.Config.OverlayTop = (int)AppWindow.Position.Y;
    }

    /// <summary>
    /// 识别途中显示运行状态。换题之后、答案回来之前，小窗里得有东西在动，
    /// 否则用户看到的是上一题的旧答案，分不清程序在跑还是已经卡死。
    /// </summary>
    public void ShowProgress(string text)
    {
        if (string.IsNullOrWhiteSpace(text))
            return;

        BusyRing.Visibility = Visibility.Visible;
        BusyRing.IsActive = true;
        Dot.Visibility = Visibility.Collapsed;

        ChoicePanel.Visibility = Visibility.Collapsed;
        TextScroller.Visibility = Visibility.Visible;
        BodyText.Text = text;
        BodyText.FontSize = BodyFontSize + 1;
        BodyText.Foreground = new SolidColorBrush(Windows.UI.Color.FromArgb(255, 147, 197, 253));

        SourceLabel.Text = "运行中";
        DetailLabel.Text = "";

        SetOpacity(App.Config.OverlayOpacity);

        if (!AppWindow.IsVisible)
            WindowHelper.ShowNoActivate(this);
    }

    /// <summary>进度态收场：恢复上一题的答案；没有上一题就收起小窗。</summary>
    public void EndProgress()
    {
        if (_lastResult is { } previous)
        {
            Render(previous);
            return;
        }

        AppWindow.Hide();
    }

    /// <summary>转圈停掉、字号回正，把窗口还原成「显示答案」的样子。</summary>
    private void RestoreChrome()
    {
        BusyRing.IsActive = false;
        BusyRing.Visibility = Visibility.Collapsed;
        Dot.Visibility = Visibility.Visible;

        BodyText.FontSize = BodyFontSize;
        BodyText.Foreground = new SolidColorBrush(TextColor());
    }

    /// <summary>设置页改动字号/颜色/透明度/尺寸后调用，立即生效。</summary>
    public void ApplyAppearance()
    {
        var color = new SolidColorBrush(TextColor());
        BigLetter.Foreground = color;
        ChoiceText.Foreground = color;
        BodyText.Foreground = new SolidColorBrush(TextColor());

        if (_lastResult is { } last)
        {
            BigLetter.FontSize = last.Letter.Length > 1
                ? Math.Max(18, LetterFontSize * 0.63)
                : LetterFontSize;
            ChoiceText.FontSize = Math.Max(9, BodyFontSize * 0.9);
            BodyText.FontSize = BodyFontSize;
        }

        ChoiceText.MaxWidth = Math.Max(80, FullWidth - 32);
        BodyText.LineHeight = Math.Max(14, BodyFontSize * 1.5);

        ApplyWindowSize();
    }

    private void ApplyWindowSize()
    {
        try
        {
            int height = _compact ? CompactHeight : FullHeight;
            WindowHelper.MoveTo(this, (int)AppWindow.Position.X, (int)AppWindow.Position.Y,
                FullWidth, height);
        }
        catch
        {
        }
    }

    private Windows.UI.Color TextColor()
    {
        double opacity = Math.Clamp(App.Config.OverlayTextOpacity, 0.1, 1.0);
        byte alpha = (byte)Math.Round(255 * opacity);
        string hex = (App.Config.OverlayFontColor ?? "").Trim().TrimStart('#');
        if (hex.Length == 6
            && int.TryParse(hex, System.Globalization.NumberStyles.HexNumber, null, out int rgb))
        {
            return Windows.UI.Color.FromArgb(alpha,
                (byte)((rgb >> 16) & 0xFF), (byte)((rgb >> 8) & 0xFF), (byte)(rgb & 0xFF));
        }
        return Windows.UI.Color.FromArgb(alpha, 255, 255, 255);
    }

    private void OnDoubleTapped(object sender, DoubleTappedRoutedEventArgs e)
    {
        _compact = !_compact;
        ApplyWindowSize();

        if (_lastResult is { } last)
        {
            Render(last);
            return;
        }

        if (_compact)
        {
            BodyText.Visibility = Visibility.Collapsed;
            DetailLabel.Visibility = Visibility.Collapsed;
            ChoiceText.Visibility = Visibility.Collapsed;
        }
        else
        {
            BodyText.Visibility = Visibility.Visible;
            DetailLabel.Visibility = Visibility.Visible;
        }
    }

    private void OnCloseClick(object sender, RoutedEventArgs e)
    {
        try
        {
            AppWindow.Hide();
        }
        catch
        {
        }
    }
}
