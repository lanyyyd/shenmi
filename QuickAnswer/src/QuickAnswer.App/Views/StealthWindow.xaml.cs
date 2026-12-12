using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using QuickAnswer.App.Interop;
using QuickAnswer.Core.Models;
using Windows.Graphics;
using static QuickAnswer.App.Interop.NativeMethods;

namespace QuickAnswer.App.Views;

/// <summary>
/// 隐蔽模式的答案浮层。
///
/// 和上一版的根本差别在「窗口位置由谁决定」：
///
///   旧版把标注画在题干/选项旁边，每帧都按 OCR 出来的包围盒 MoveAndResize 一次。
///   后果就是用户看到的「乱跑」—— 换题、页面滚动、某个选项被识别成两行，
///   包围盒都会变，窗口于是跟着跳；再叠加一层 DIP/物理像素换算，
///   高缩放下还会偏出去一截。
///
///   新版是一张固定尺寸的卡片：**默认停在屏幕中央**，位置只由用户拖动决定，
///   并记进配置（StealthLeft / StealthTop），下次开还是那儿。
///   代价是不能再指着某个选项画三角，但卡片里本来就写着答案字母，信息没丢。
///
///   另外两个约束：
///   · 点击不激活（WM_MOUSEACTIVATE → MA_NOACTIVATE），拖动时不抢焦点，
///     用户在题目软件里打字不会断；
///   · 背景不透明度来自设置项，0 = 完全不画背景色（只剩文字）。
/// </summary>
public sealed partial class StealthWindow : Window
{
    private const int MinWidth = 232;
    private const int TextCardWidth = 300;
    private const int LetterCardWidth = 148;
    private const int MinHeight = 76;
    private const int MaxHeight = 220;

    /// <summary>卡片内边距（左右各 16）+ 抬头行 16 + 行距 7，见 XAML。</summary>
    private const int ChromeHeight = 22 + 16 + 7;
    private const int SidePadding = 32;

    private static readonly Windows.UI.Color BgColor = Windows.UI.Color.FromArgb(255, 15, 23, 42);
    private static readonly Windows.UI.Color LetterColor = Windows.UI.Color.FromArgb(255, 74, 222, 128);
    private static readonly Windows.UI.Color BodyColor = Windows.UI.Color.FromArgb(255, 241, 245, 249);

    // 没有背景色时只能靠文字自己立住：换成深一点的绿，压在白底试卷上也看得清
    private static readonly Windows.UI.Color LetterColorNoBg = Windows.UI.Color.FromArgb(255, 5, 150, 105);
    private static readonly Windows.UI.Color BodyColorNoBg = Windows.UI.Color.FromArgb(255, 6, 78, 59);

    private bool _ready;
    private bool _placed;

    /// <summary>字号以设置里的 54 为基准等比换算，和普通小窗保持一致的观感。</summary>
    private double FontScale => Math.Clamp(App.Config.OverlayFontSize, 20, 120) / 54.0;
    private double UiScale => Math.Clamp(App.Config.OverlayScale, 0.7, 1.6);
    private double LetterFontSize => Math.Clamp(40 * FontScale, 14, 96);
    private double BodyFontSize => Math.Clamp(14.5 * FontScale, 8, 40);

    private bool _dragging;
    private int _dragCursorX, _dragCursorY;
    private int _dragOriginX, _dragOriginY;

    /// <summary>按下时的绝对光标位置与时间，用来区分「点一下」和「拖动」。</summary>
    private int _pressX, _pressY;
    private long _pressTicks;
    private bool _movedFar;

    private int _logicalW = MinWidth;
    private int _logicalH = MinHeight;
    private int _left;
    private int _top;

    private double _opacity = 0.30;

    /// <summary>当前卡片对应的、可以放进剪贴板的那段字。</summary>
    private string _copyText = "";

    /// <summary>最近一次成功的答案。进度态结束后要能原样恢复。</summary>
    private AnswerResult? _lastResult;

    private int _flashToken;

    private const string HintText = "点击复制 · 拖动移位";

    /// <summary>移动超过这么多物理像素就算拖动，不算点击。手抖几个像素很正常（200% 缩放下尤其）。</summary>
    private const int TapSlop = 8;

    /// <summary>按住超过这个时长就不当点击了（长按拖沓的人不至于误触发复制）。</summary>
    private const int TapMaxMs = 900;

    public StealthWindow()
    {
        InitializeComponent();

        Title = "QuickAnswer 答案浮层";

        _opacity = Math.Clamp(App.Config.OverlayOpacity, 0, 1);

        WindowHelper.MakeOverlay(this);
        WindowHelper.EnableTransparency(this);
        WindowHelper.SuppressEraseBackground(this);

        // 不抢焦点：拖动结束（甚至拖动过程中）焦点仍在题目软件上
        WindowHelper.NoActivate(this);

        // 默认可以拖；设置里开了「点击穿透」就整层交还给下层窗口
        WindowHelper.EnableClickThrough(this, () => App.Config.StealthClickThrough);

        // 事件挂在最外层 Grid 上：透明度 0 时卡片自己 Background 是 null，
        // 那一层不参与命中测试，挂在它上面就拖不动了
        Hit.PointerPressed += OnPointerPressed;
        Hit.PointerMoved += OnPointerMoved;
        Hit.PointerReleased += OnPointerReleased;
        Hit.PointerCaptureLost += (_, _) => _dragging = false;
        Activated += OnFirstActivated;
        AppWindow.Hide();
    }

    private void OnFirstActivated(object sender, WindowActivatedEventArgs args)
    {
        if (_ready)
            return;
        _ready = true;

        if (App.Config.ProtectFromCapture)
            WindowHelper.ProtectFromCapture(this);
    }

    // ---------------------------------------------------------------- 呈现

    public void Render(AnswerResult result)
    {
        _lastResult = result;

        if (!ApplyContent(result))
        {
            Clear();
            return;
        }

        ApplyOpacity();
        PlaceWindow();

        WindowHelper.ShowNoActivate(this);

        if (App.Config.ProtectFromCapture)
            WindowHelper.ProtectFromCapture(this);
    }

    /// <summary>
    /// 识别途中把卡片切成「运行状态」：换题之后、答案回来之前，卡片上要有东西在动。
    ///
    /// 不这么做的话，用户按下下一题只看到上一题的旧答案挂在那里，
    /// 分不清是程序在跑还是已经卡死 —— 这也是"循环搜题好像没反应"的来源之一。
    /// </summary>
    public void ShowProgress(string text)
    {
        if (string.IsNullOrWhiteSpace(text))
            return;

        _flashToken++;      // 作废还没执行的「已复制」提示定时器
        _copyText = "";     // 进度态没有可复制的内容

        BusyRing.Visibility = Visibility.Visible;
        BusyRing.IsActive = true;
        Dot.Visibility = Visibility.Collapsed;

        LetterText.Visibility = Visibility.Collapsed;
        BodyText.Visibility = Visibility.Visible;
        BodyText.Text = text;
        BodyText.FontSize = BodyFontSize + 1;

        SourceLabel.Text = "运行中";
        HintLabel.Text = HintText;

        _logicalW = (int)Math.Round(MinWidth * UiScale);
        _logicalH = (int)Math.Round(MinHeight * UiScale);

        ApplyOpacity();

        // 放在 ApplyOpacity 之后：它会按「有没有背景」重设文字颜色
        BodyText.Foreground = new SolidColorBrush(Windows.UI.Color.FromArgb(255, 147, 197, 253));

        PlaceWindow();
        WindowHelper.ShowNoActivate(this);

        if (App.Config.ProtectFromCapture)
            WindowHelper.ProtectFromCapture(this);
    }

    /// <summary>
    /// 进度态收场：恢复上一题的答案。没有上一题（第一次识别）就把卡片收起来。
    /// 没走到这一步的进度态会一直挂着「AI 思考中…」，看起来像卡死。
    /// </summary>
    public void EndProgress()
    {
        if (_lastResult is { } previous && ApplyContent(previous))
        {
            ApplyOpacity();
            PlaceWindow();
            WindowHelper.ShowNoActivate(this);
            return;
        }

        Clear();
    }

    /// <summary>把卡片还原成「显示答案」的样子：转圈停掉、字号回正。</summary>
    private void RestoreChrome()
    {
        BusyRing.IsActive = false;
        BusyRing.Visibility = Visibility.Collapsed;
        Dot.Visibility = Visibility.Visible;

        BodyText.FontSize = BodyFontSize;
    }

    public void Clear()
    {
        _dragging = false;
        _copyText = "";
        AppWindow.Hide();
    }

    /// <summary>设置页「复位」用：丢掉记忆位置，回到屏幕中央。</summary>
    public void ResetPosition()
    {
        App.Config.StealthLeft = -1;
        App.Config.StealthTop = -1;
        _placed = false;

        if (_logicalW > 0 && AppWindow.Size.Width > 0)
        {
            PlaceWindow();
            if (AppWindow.IsVisible)
                WindowHelper.ShowNoActivate(this);
        }
    }

    public void SetOpacity(double opacity)
    {
        _opacity = Math.Clamp(opacity, 0, 1);
        ApplyOpacity();
    }

    /// <summary>设置页改动字体颜色/字号/文字透明度/尺寸后调用，立即生效。</summary>
    public void ApplyAppearance()
    {
        if (_lastResult is { } last && ApplyContent(last))
        {
            ApplyOpacity();
            PlaceWindow();

            if (AppWindow.IsVisible)
                WindowHelper.ShowNoActivate(this);
            return;
        }

        ApplyOpacity();
    }

    private bool ApplyContent(AnswerResult result)
    {
        RestoreChrome();

        var letter = (result.Letter ?? "").Trim();
        var text = (result.Text ?? "").Trim();

        if (letter.Length == 0 && text.Length == 0 && string.IsNullOrWhiteSpace(result.Detail))
            return false;

        bool hasLetter = letter.Length > 0;

        LetterText.Visibility = hasLetter ? Visibility.Visible : Visibility.Collapsed;
        LetterText.Text = letter;
        LetterText.FontSize = letter.Length > 1 ? LetterFontSize * 0.65 : LetterFontSize;

        BodyText.Visibility = text.Length > 0 ? Visibility.Visible : Visibility.Collapsed;
        BodyText.Text = text;
        BodyText.FontSize = BodyFontSize;

        SourceLabel.Text = string.IsNullOrWhiteSpace(result.Detail)
            ? (result.Source.Length > 0 ? result.Source : "QuickAnswer")
            : (result.Source.Length > 0 ? $"{result.Source} · {result.Detail}" : result.Detail);

        Dot.Fill = new SolidColorBrush(result.Source switch
        {
            "题库" => Windows.UI.Color.FromArgb(255, 74, 222, 128),
            "题库·待核验" => Windows.UI.Color.FromArgb(255, 251, 191, 36),
            _ => Windows.UI.Color.FromArgb(255, 96, 165, 250),
        });

        MeasureCard(hasLetter, letter, text);

        // 复制用「整理过」的文本：主观题去掉「答案：」抬头，客观题优先给字母
        _copyText = result.CopyText;
        return true;
    }

    /// <summary>
    /// 按内容估算卡片尺寸。窗口大小必须自己算：WinUI 3 的 Window 没有 SizeToContent，
    /// 而窗口比内容大一圈的话，透明区域虽然看不见，却照样吃鼠标点击。
    /// </summary>
    private void MeasureCard(bool hasLetter, string letter, string text)
    {
        double letterSize = hasLetter ? (letter.Length > 1 ? LetterFontSize * 0.65 : LetterFontSize) : 0;
        int letterWidth = hasLetter ? (int)Math.Round(letter.Length * letterSize * 0.72) : 0;

        // 只有字母 → 小卡片；有正文 → 固定 300 宽，太长就换行 + 省略号，
        // 不让窗口横着铺满屏幕。「浮层大小」在此基础上整体缩放。
        int baseWidth = text.Length == 0
            ? (hasLetter ? LetterCardWidth : MinWidth)
            : TextCardWidth;
        int width = (int)Math.Round(baseWidth * UiScale);

        int textWidth = Math.Max(60, width - SidePadding - (hasLetter ? letterWidth + 12 : 0));
        double perChar = Math.Max(6.0, BodyFontSize * 0.95);
        int perLine = Math.Max(4, (int)(textWidth / perChar));
        int lines = text.Length == 0
            ? 0
            : Math.Clamp((text.Length + perLine - 1) / perLine, 1, 8);

        double lineHeight = Math.Max(14, BodyFontSize * 1.45);
        int bodyHeight = text.Length == 0
            ? (hasLetter ? (int)Math.Round(Math.Max(letterSize * 1.2, lineHeight)) : (int)Math.Round(lineHeight))
            : (int)Math.Round(Math.Max(lines * lineHeight, hasLetter ? letterSize * 1.2 : lineHeight));

        int chrome = (int)Math.Round(ChromeHeight * UiScale);
        int minHeight = (int)Math.Round(MinHeight * UiScale);
        int maxHeight = (int)Math.Round(MaxHeight * UiScale);

        _logicalW = Math.Max(160, width);
        _logicalH = Math.Clamp(chrome + bodyHeight, minHeight, maxHeight);
    }

    private void ApplyOpacity()
    {
        // 0.95 封顶：全不透明既不好看，也没人需要
        byte alpha = (byte)Math.Round(255 * Math.Clamp(_opacity, 0, 0.95));

        if (alpha == 0)
        {
            // 透明度拉到 0 = 没有背景色，只剩文字
            Card.Background = null;
            Card.BorderBrush = null;
        }
        else
        {
            Card.Background = new SolidColorBrush(
                Windows.UI.Color.FromArgb(alpha, BgColor.R, BgColor.G, BgColor.B));
            Card.BorderBrush = new SolidColorBrush(
                Windows.UI.Color.FromArgb((byte)Math.Min(255, alpha + 50), 255, 255, 255));
        }

        bool noBg = alpha == 0;

        byte textAlpha = (byte)Math.Round(255 * Math.Clamp(App.Config.OverlayTextOpacity, 0.1, 1.0));

        bool custom = TryParseFontColor(out var customColor);
        bool defaultWhite = customColor.R == 255 && customColor.G == 255 && customColor.B == 255;

        if (custom && !(noBg && defaultWhite))
        {
            // 用户自己挑的颜色优先，文字透明度独立于背景透明度
            var color = Windows.UI.Color.FromArgb(textAlpha, customColor.R, customColor.G, customColor.B);
            LetterText.Foreground = new SolidColorBrush(color);
            BodyText.Foreground = new SolidColorBrush(color);
        }
        else
        {
            // 默认白色 + 没有背景：白字压在白卷子上看不见，退回深色一套
            LetterText.Foreground = new SolidColorBrush(WithAlpha(noBg ? LetterColorNoBg : LetterColor, textAlpha));
            BodyText.Foreground = new SolidColorBrush(WithAlpha(noBg ? BodyColorNoBg : BodyColor, textAlpha));
        }

        var minor = new SolidColorBrush(noBg
            ? Windows.UI.Color.FromArgb(textAlpha, 71, 85, 105)
            : Windows.UI.Color.FromArgb(textAlpha, 148, 163, 184));
        SourceLabel.Foreground = minor;
        HintLabel.Foreground = minor;
    }

    private static bool TryParseFontColor(out Windows.UI.Color color)
    {
        string hex = (App.Config.OverlayFontColor ?? "").Trim().TrimStart('#');
        if (hex.Length == 6
            && int.TryParse(hex, System.Globalization.NumberStyles.HexNumber, null, out int rgb))
        {
            color = Windows.UI.Color.FromArgb(255,
                (byte)((rgb >> 16) & 0xFF), (byte)((rgb >> 8) & 0xFF), (byte)(rgb & 0xFF));
            return true;
        }

        color = Windows.UI.Color.FromArgb(255, 255, 255, 255);
        return false;
    }

    private static Windows.UI.Color WithAlpha(Windows.UI.Color color, byte alpha)
        => Windows.UI.Color.FromArgb(alpha, color.R, color.G, color.B);

    // ---------------------------------------------------------------- 定位

    private void PlaceWindow()
    {
        int physW = WindowHelper.ToPhysical(this, _logicalW);
        int physH = WindowHelper.ToPhysical(this, _logicalH);

        if (!_placed)
        {
            var area = TargetWorkArea();

            if (App.Config.StealthLeft >= 0 && App.Config.StealthTop >= 0)
            {
                // 上次拖到的位置
                _left = App.Config.StealthLeft;
                _top = App.Config.StealthTop;
            }
            else
            {
                // 默认：屏幕正中间
                _left = area.X + (area.Width - physW) / 2;
                _top = area.Y + (area.Height - physH) / 2;
            }

            _placed = true;
        }

        // 每次都要夹一次：进度态和答案态宽度不同（232 vs 300），
        // 卡片贴在屏幕右边时变宽会顶出屏幕外
        var work = WindowHelper.WorkAreaAt(this, _left + physW / 2, _top + physH / 2);
        _left = ClampX(work, _left, physW);
        _top = ClampY(work, _top, physH);

        // 后续换题只改内容，不再动位置 —— 这就是「不乱跑」的关键
        WindowHelper.MoveToPhysical(this, _left, _top, physW, physH);
    }

    /// <summary>浮层该落在哪块显示器：框选区域所在那块，没框选就用主屏。</summary>
    private RectInt32 TargetWorkArea()
    {
        if (App.Config.Region is { } r)
            return WindowHelper.WorkAreaAt(this, r.X + r.Width / 2, r.Y + r.Height / 2);

        var work = WindowHelper.WorkArea(this);
        return WindowHelper.WorkAreaAt(this, work.X + work.Width / 2, work.Y + work.Height / 2);
    }

    private static int ClampX(RectInt32 area, int left, int width)
    {
        // 至少留 72px 在屏幕里，不然拖出去就找不回来了
        int min = area.X - width + 72;
        int max = area.X + area.Width - 72;
        return min > max ? area.X : Math.Clamp(left, min, max);
    }

    private static int ClampY(RectInt32 area, int top, int height)
    {
        int min = area.Y;
        int max = area.Y + area.Height - 40;
        return min > max ? area.Y : Math.Clamp(top, min, max);
    }

    // ---------------------------------------------------------------- 拖动

    private void OnPointerPressed(object sender, PointerRoutedEventArgs e)
    {
        if (App.Config.StealthClickThrough)
            return;

        if (!GetCursorPos(out var cursor))
            return;

        // 用光标绝对坐标算位移：窗口自己在动，用相对坐标会越拖越飘
        _dragging = true;
        _dragCursorX = cursor.X;
        _dragCursorY = cursor.Y;
        _dragOriginX = AppWindow.Position.X;
        _dragOriginY = AppWindow.Position.Y;

        // 同一个按下还要负责分辨「点一下复制」和「拖走」
        _pressX = cursor.X;
        _pressY = cursor.Y;
        _pressTicks = Environment.TickCount64;
        _movedFar = false;

        Hit.CapturePointer(e.Pointer);
        e.Handled = true;
    }

    private void OnPointerMoved(object sender, PointerRoutedEventArgs e)
    {
        if (!_dragging)
            return;

        if (!GetCursorPos(out var cursor))
            return;

        int dx = cursor.X - _dragCursorX;
        int dy = cursor.Y - _dragCursorY;

        if (!_movedFar && Math.Abs(cursor.X - _pressX) + Math.Abs(cursor.Y - _pressY) > TapSlop)
            _movedFar = true;

        int left = _dragOriginX + dx;
        int top = _dragOriginY + dy;

        var area = WindowHelper.WorkAreaAt(this, cursor.X, cursor.Y);
        var size = AppWindow.Size;

        _left = ClampX(area, left, size.Width);
        _top = ClampY(area, top, size.Height);

        WindowHelper.MoveToPhysical(this, _left, _top, size.Width, size.Height);
        e.Handled = true;
    }

    private void OnPointerReleased(object sender, PointerRoutedEventArgs e)
    {
        if (!_dragging)
            return;

        _dragging = false;
        Hit.ReleasePointerCapture(e.Pointer);

        App.Config.StealthLeft = _left;
        App.Config.StealthTop = _top;
        App.Config.Save();

        // 没挪动、也没按太久 → 这是「点了一下」，复制答案
        bool tap = !_movedFar && Environment.TickCount64 - _pressTicks <= TapMaxMs;
        if (tap)
            CopyAnswer();

        e.Handled = true;
    }

    // ---------------------------------------------------------------- 复制

    /// <summary>
    /// 把当前答案放进剪贴板。
    ///
    /// 主观题复制正文，客观题复制字母（见 AnswerResult.CopyText）。
    /// 返回值只用于界面提示 —— 剪贴板被别的程序占住时失败很正常。
    /// </summary>
    public bool CopyAnswer()
    {
        // 进度态下没有可复制的东西，别闪一句「剪贴板被占用」误导人
        if (_copyText.Length == 0)
            return false;

        bool ok = ClipboardWriter.SetText(_copyText);
        NotifyCopied(ok);
        return ok;
    }

    /// <summary>自动复制之后由主窗口回调，让用户知道剪贴板里已经有答案了。</summary>
    public void NotifyCopied(bool ok)
    {
        int token = ++_flashToken;

        HintLabel.Text = ok ? "已复制 ✓" : "剪贴板被占用";
        HintLabel.Foreground = new SolidColorBrush(
            ok ? Windows.UI.Color.FromArgb(255, 74, 222, 128)
               : Windows.UI.Color.FromArgb(255, 248, 113, 113));

        // 1.4 秒后撤回提示。token 是防止连续换题时旧定时器把新提示冲掉。
        try
        {
            _ = DispatcherQueue.TryEnqueue(async () =>
            {
                await Task.Delay(1400);
                if (token != _flashToken)
                    return;

                HintLabel.Text = HintText;
                ApplyOpacity();          // 顺便把配色还原（无背景时是另一套颜色）
            });
        }
        catch
        {
            // 窗口正在关闭时排队会失败，提示留在上面无所谓
        }
    }
}
