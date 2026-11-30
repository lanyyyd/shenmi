using System.Collections.ObjectModel;
using System.ComponentModel;
using System.Diagnostics;
using System.IO;
using Microsoft.UI.Dispatching;
using Microsoft.UI.Input;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Controls.Primitives;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Imaging;
using Microsoft.UI.Xaml.Navigation;
using SteamEyaWinUI.Localization;
using SteamEyaWinUI.Services;
using Windows.Storage;
using Windows.Storage.Pickers;
using VirtualKey = Windows.System.VirtualKey;
using Windows.UI;
using Windows.UI.Core;

namespace SteamEyaWinUI.Pages;

public sealed partial class SettingsPage : Page, INotifyPropertyChanged
{
    private readonly DispatcherQueue _dispatcherQueue = DispatcherQueue.GetForCurrentThread();

    // 代码设置 ComboBox.SelectedItem 会触发 SelectionChanged，置位以区分“用户选择”与“初始同步”，避免回写/重复应用。
    private bool _syncing;
    private bool _languageItemsBuilt;

    // 自定义背景可选类型：图片（含 GIF）+ 视频（静音循环播放）。
    private static readonly string[] BackgroundImageExtensions =
        [".png", ".jpg", ".jpeg", ".gif", ".bmp", ".mp4", ".m4v", ".mov", ".wmv", ".avi", ".mkv"];

    private bool _pickingBackground;
    // 下载进度回调是排队到 UI 线程的，切到「应用」阶段后要屏蔽迟到的百分比
    private bool _reportingWallpaperProgress;
    private bool _recordingScreenshotHotkey;

    // 更新镜像源列表（ListView 直接拖动重排这个集合）。
    private readonly ObservableCollection<MirrorRow> _mirrors = [];
    private bool _mirrorTesting;

    public SettingsPage()
    {
        // XAML 初始化取色器/滑杆/开关时可能触发变更事件；暂时屏蔽，避免首帧用默认值覆盖已保存设置。
        _syncing = true;
        InitializeComponent();
        MirrorList.ItemsSource = _mirrors;
        _syncing = false;

        // 语言切换后，让本页所有 {x:Bind Strings.Get(...), Mode=OneWay} 重新求值（主题项文本等）。
        Loc.LanguageChanged += OnLanguageChanged;
        NetworkModeService.StateChanged += OnNetworkModeStateChanged;
    }

    public event PropertyChangedEventHandler? PropertyChanged;

    /// <summary>XAML 绑定入口：{x:Bind Strings.Get('Key'), Mode=OneWay}。</summary>
    internal LocalizedStrings Strings => Loc.Strings;

    protected override void OnNavigatedTo(NavigationEventArgs e)
    {
        base.OnNavigatedTo(e);
        BuildLanguageItems();
        BuildModeItems();
        SyncFromSettings();
    }

    private void OnLanguageChanged()
    {
        _dispatcherQueue.TryEnqueue(() =>
        {
            PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(Strings)));

            // 主题项 Content 经 x:Bind 已换语言，但 ComboBox 关闭态的“选中框”显示的是选中项内容的快照，
            // 不会自动重读——把 SelectedItem 重置一轮强制刷新。同一 UI 回调内同步完成，中间空态不渲染，无闪烁。
            // （语言下拉的项是各语言自称名，不随界面语言变，故无需处理。）
            var theme = ThemeComboBox.SelectedItem;
            if (theme is not null)
            {
                _syncing = true;
                ThemeComboBox.SelectedItem = null;
                ThemeComboBox.SelectedItem = theme;
                _syncing = false;
            }

            // 聊天室运行模式下拉同理：选中项内容是本地化的，重置 SelectedItem 强制刷新显示。
            var chatMode = ChatModeComboBox.SelectedItem;
            if (chatMode is not null)
            {
                _syncing = true;
                ChatModeComboBox.SelectedItem = null;
                ChatModeComboBox.SelectedItem = chatMode;
                _syncing = false;
            }

            // 玻璃材质下拉项内容是本地化的，重置 SelectedItem 强制刷新显示。
            var glassMaterial = GlassMaterialComboBox.SelectedItem;
            if (glassMaterial is not null)
            {
                _syncing = true;
                GlassMaterialComboBox.SelectedItem = null;
                GlassMaterialComboBox.SelectedItem = glassMaterial;
                _syncing = false;
            }

            UpdateGlassControls();

            // 未设置时 SteamPathText 显示的是本地化占位文案，需随语言刷新（已设置时是中性路径，刷新无副作用）。
            UpdateSteamPathText();

            // 背景文件状态文案是代码设置的，语言切换后重算。
            UpdateCustomBackgroundControls();
            UpdateDownloadDirText();
            BuildNotifyModeItems(AppState.SettingsService.Load().NotificationMode);
            BuildModeItems();
            RefreshModeStatus();

            if (!_recordingScreenshotHotkey)
            {
                var current = AppState.SettingsService.Load();
                ScreenshotHotkeyBox.Text = ScreenshotService.FormatHotkey(
                    current.ScreenshotHotkeyMods, current.ScreenshotHotkeyVk);
            }
        });
    }

    /// <summary>按已加载的语言包动态生成语言下拉项（只建一次）。语言自称名不随界面语言变化。</summary>
    private void BuildLanguageItems()
    {
        if (_languageItemsBuilt)
        {
            return;
        }

        foreach (var pack in Loc.AvailablePacks)
        {
            LanguageComboBox.Items.Add(new ComboBoxItem { Content = pack.Name, Tag = pack.Code });
        }

        _languageItemsBuilt = true;
    }

    /// <summary>按当前界面语言重建运行模式下拉项（自动 / 在线 / 离线），并保持已选偏好。</summary>
    private void BuildModeItems()
    {
        _syncing = true;
        try
        {
            var current = (NetworkModeComboBox.SelectedItem as ComboBoxItem)?.Tag as string
                ?? NetworkModeService.Preference;

            NetworkModeComboBox.Items.Clear();
            foreach (var (tag, key) in new[]
                     {
                         (NetworkModeService.ModeAuto, "Mode_Auto"),
                         (NetworkModeService.ModeOnline, "Mode_Online"),
                         (NetworkModeService.ModeOffline, "Mode_Offline"),
                     })
            {
                NetworkModeComboBox.Items.Add(new ComboBoxItem { Content = Loc.T(key), Tag = tag });
            }

            NetworkModeComboBox.SelectedItem = FindByTag(NetworkModeComboBox, current);
        }
        finally
        {
            _syncing = false;
        }
    }

    private void SyncModeSelection()
    {
        _syncing = true;
        try
        {
            NetworkModeComboBox.SelectedItem =
                FindByTag(NetworkModeComboBox, NetworkModeService.Preference);
        }
        finally
        {
            _syncing = false;
        }
    }

    /// <summary>显示当前运行态与上次检测结果。</summary>
    private void RefreshModeStatus()
    {
        if (NetworkStatusText is null)
        {
            return;
        }

        var last = NetworkModeService.LastProbeAt is { } time
            ? time.ToString("HH:mm:ss")
            : Loc.T("Mode_Status_None");
        var network = NetworkModeService.LastProbeOk switch
        {
            true => Loc.T("Mode_Status_Ok"),
            false => Loc.T("Mode_Status_Fail"),
            null => Loc.T("Mode_Status_None")
        };

        NetworkStatusText.Text = Loc.Tf(
            "Mode_Status_Format",
            Loc.T(SessionState.Offline ? "Mode_Label_Offline" : "Mode_Label_Online"),
            last, network);
    }

    private async void NetworkModeComboBox_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (_syncing)
        {
            return;
        }

        if (NetworkModeComboBox.SelectedItem is not ComboBoxItem item || item.Tag is not string mode)
        {
            return;
        }

        NetworkModeComboBox.IsEnabled = false;
        try
        {
            await NetworkModeService.ApplyPreferenceAsync(mode);
        }
        finally
        {
            NetworkModeComboBox.IsEnabled = true;
        }

        SyncModeSelection();
        RefreshModeStatus();
    }

    private async void ModeProbeButton_Click(object sender, RoutedEventArgs e)
    {
        ModeProbeButton.IsEnabled = false;
        try
        {
            await NetworkModeService.ProbeAsync(manual: true);
        }
        finally
        {
            ModeProbeButton.IsEnabled = true;
        }
        RefreshModeStatus();
    }

    private void OnNetworkModeStateChanged()
    {
        _dispatcherQueue.TryEnqueue(() =>
        {
            SyncModeSelection();
            RefreshModeStatus();
        });
    }

    /// <summary>按当前语言与已保存主题选中对应下拉项；过程中屏蔽 SelectionChanged 处理。</summary>
    private void SyncFromSettings()
    {
        _syncing = true;
        try
        {
            var settings = AppState.SettingsService.Load();
            LanguageComboBox.SelectedItem = FindByTag(LanguageComboBox, Loc.CurrentCode);
            ThemeComboBox.SelectedItem = FindByTag(ThemeComboBox, settings.Theme) ?? ThemeComboBox.Items[0];
            ChatModeComboBox.SelectedItem = FindByTag(ChatModeComboBox, NormalizeChatMode(settings.ChatMode));

            SetThemeColorPickerColor(AppState.UiColorService.BaseColor);
            UpdateThemeColorControls(settings);
            CustomBackgroundToggle.IsOn = settings.CustomBackgroundEnabled &&
                AppState.SettingsService.GetCustomBackgroundImagePath(settings) is not null;
            CustomBackgroundOpacitySlider.Value = Math.Clamp(settings.CustomBackgroundOpacity, 0.1, 0.9);
            UpdateCustomBackgroundControls();
            DownloadThreadBox.Value = Math.Clamp(settings.DownloadThreadCount, 1, 256);
            GlassEnabledToggle.IsOn = settings.GlassEnabled;
            GlassEffectToggle.IsOn = settings.GlassEffectEnabled;
            GlassMaterialComboBox.SelectedItem =
                FindByTag(GlassMaterialComboBox, NormalizeGlassMaterial(settings.GlassMaterial)) ??
                GlassMaterialComboBox.Items[0];
            GlassBlurSlider.Value = Math.Clamp(settings.GlassBlurRadius, 0, 64);
            GlassRefractionSlider.Value = Math.Clamp(settings.GlassRefractionStrength, 0, 128);
            GlassDispersionSlider.Value = Math.Clamp(settings.GlassDispersionStrength, 0, 16);
            GlassTintSlider.Value = Math.Clamp(settings.GlassTintOpacity, 0, 1);
            RefreshMirrorList();
            BuildNotifyModeItems(settings.NotificationMode);
            IslandDurationBox.Value = Math.Clamp(settings.IslandDurationSeconds, 1, 30);
            DebugModeSwitch.IsOn = settings.DebugMode;
            LogPathText.Text = AppLog.LogFilePath;
            RefreshNotifyDiagnostics();
            ScreenshotHotkeyBox.Text = ScreenshotService.FormatHotkey(
                settings.ScreenshotHotkeyMods, settings.ScreenshotHotkeyVk);
            SyncModeSelection();
            RefreshModeStatus();
        }
        finally
        {
            _syncing = false;
        }

        DataFolderPathText.Text = AppState.SettingsService.AppFolderPath;
        UpdateSteamPathText();
        UpdateDownloadDirText();
        UpdateGlassControls();
    }

    /// <summary>显示当前持久化的 Steam 安装目录；未设置时显示占位文案（启动会自动检测）。</summary>
    private void UpdateSteamPathText()
    {
        SteamPathText.Text = SteamPathCoordinator.GetPersistedInstallPath() ?? Loc.T("Settings_SteamPath_NotSet");
    }

    private void UpdateDownloadDirText()
    {
        if (DownloadDirText is null)
        {
            return;
        }

        var settings = AppState.SettingsService.Load();
        DownloadDirText.Text = string.IsNullOrWhiteSpace(settings.DownloadDirectory)
            ? Loc.Tf("Settings_Download_Dir_Default_Format", DownloadPaths.DefaultDirectory)
            : DownloadPaths.ResolveDirectory(settings);
    }

    private void DownloadThreadBox_ValueChanged(NumberBox sender, NumberBoxValueChangedEventArgs args)
    {
        if (_syncing)
        {
            return;
        }

        var value = double.IsNaN(args.NewValue)
            ? AppSettings.DefaultDownloadThreadCount
            : (int)args.NewValue;

        var settings = AppState.SettingsService.Load();
        settings.DownloadThreadCount = Math.Clamp(value, 1, 256);
        AppState.SettingsService.Save(settings);
    }

    private async void DownloadDirButton_Click(object sender, RoutedEventArgs e)
    {
        try
        {
            var picker = new FolderPicker
            {
                SuggestedStartLocation = PickerLocationId.Downloads
            };
            picker.FileTypeFilter.Add("*");

            // 无打包 WinUI：选择器必须显式绑定窗口句柄。
            WinRT.Interop.InitializeWithWindow.Initialize(picker, MainWindow.Hwnd);

            var folder = await picker.PickSingleFolderAsync();
            if (folder is null)
            {
                return;
            }

            var settings = AppState.SettingsService.Load();
            settings.DownloadDirectory = folder.Path;
            AppState.SettingsService.Save(settings);

            UpdateDownloadDirText();
            AppState.ShowStatus(Loc.T("Settings_Download_Dir_Changed"), InfoBarSeverity.Success);
        }
        catch (Exception ex)
        {
            AppState.ShowStatus(Loc.Tf("Settings_Download_Dir_ChangeFailed_Format", ex.Message), InfoBarSeverity.Error);
        }
    }

    private void DownloadDirResetButton_Click(object sender, RoutedEventArgs e)
    {
        var settings = AppState.SettingsService.Load();
        settings.DownloadDirectory = null;
        AppState.SettingsService.Save(settings);
        UpdateDownloadDirText();
    }

    // ---------- 更新镜像源 ----------

    /// <summary>把设置里的镜像源填入列表（未配置时用内置默认）。</summary>
    private void RefreshMirrorList()
    {
        var sources = UpdateService.GetConfiguredMirrors();
        _mirrors.Clear();
        foreach (var source in sources)
        {
            _mirrors.Add(new MirrorRow { Url = source });
        }
    }

    private void SaveMirrorOrder()
    {
        var settings = AppState.SettingsService.Load();
        settings.UpdateMirrors = _mirrors.Select(row => row.Url).ToList();
        AppState.SettingsService.Save(settings);
    }

    private void MirrorList_DragItemsCompleted(ListViewBase sender, DragItemsCompletedEventArgs args)
    {
        // ListView 内部已把 ObservableCollection 重排，落盘即保留新顺序。
        SaveMirrorOrder();
        MirrorStatusText.Text = string.Empty;
    }

    private void RemoveMirrorButton_Click(object sender, RoutedEventArgs e)
    {
        if ((sender as FrameworkElement)?.DataContext is not MirrorRow row)
        {
            return;
        }

        _mirrors.Remove(row);
        SaveMirrorOrder();
        MirrorStatusText.Text = string.Empty;
    }

    private void AddMirrorButton_Click(object sender, RoutedEventArgs e) => AddMirrorFromInput();

    private void MirrorInputBox_KeyDown(object sender, KeyRoutedEventArgs e)
    {
        if (e.Key == VirtualKey.Enter)
        {
            AddMirrorFromInput();
            e.Handled = true;
        }
    }

    private void AddMirrorFromInput()
    {
        var normalized = UpdateService.NormalizeMirrors([MirrorInputBox.Text]);
        if (normalized.Count == 0)
        {
            MirrorStatusText.Text = Loc.T("Settings_Mirror_Invalid");
            return;
        }

        var url = normalized[0];
        if (_mirrors.Any(row => string.Equals(row.Url, url, StringComparison.OrdinalIgnoreCase)))
        {
            MirrorStatusText.Text = Loc.T("Settings_Mirror_Duplicate");
            return;
        }

        _mirrors.Add(new MirrorRow { Url = url });
        MirrorInputBox.Text = string.Empty;
        MirrorStatusText.Text = string.Empty;
        SaveMirrorOrder();
    }

    private void MirrorResetButton_Click(object sender, RoutedEventArgs e)
    {
        _mirrors.Clear();
        foreach (var source in UpdateService.DefaultMirrors)
        {
            _mirrors.Add(new MirrorRow { Url = source });
        }

        SaveMirrorOrder();
        MirrorStatusText.Text = string.Empty;
    }

    private async void MirrorSpeedTestButton_Click(object sender, RoutedEventArgs e)
    {
        if (_mirrorTesting || _mirrors.Count == 0)
        {
            return;
        }

        _mirrorTesting = true;
        MirrorSpeedTestButton.IsEnabled = false;
        MirrorStatusText.Text = Loc.T("Settings_Mirror_Testing");

        try
        {
            var rows = _mirrors.ToList();
            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(12));
            var results = await Task.WhenAll(
                rows.Select(row => UpdateService.ProbeMirrorLatencyAsync(row.Url, cts.Token)));

            for (var i = 0; i < rows.Count; i++)
            {
                rows[i].SetLatency(results[i]);
            }

            // 延迟升序重排（不可达排在最后，同延迟保持原顺序）。
            var ordered = rows.OrderBy(row => row.LatencyMs ?? long.MaxValue).ToList();
            _mirrors.Clear();
            foreach (var row in ordered)
            {
                _mirrors.Add(row);
            }

            SaveMirrorOrder();
            MirrorStatusText.Text = Loc.T("Settings_Mirror_TestDone");
        }
        catch (Exception ex)
        {
            AppLog.Warn($"镜像源测速失败：{ex.Message}");
            MirrorStatusText.Text = Loc.Tf("Settings_Mirror_TestFailed_Format", ex.Message);
        }
        finally
        {
            _mirrorTesting = false;
            MirrorSpeedTestButton.IsEnabled = true;
        }
    }

    // ---------- 截图快捷键 ----------

    private void ScreenshotRecordButton_Click(object sender, RoutedEventArgs e)
    {
        _recordingScreenshotHotkey = true;
        ScreenshotHotkeyBox.Text = Loc.T("Settings_Screenshot_PressKeys");
        ScreenshotHotkeyBox.Focus(FocusState.Programmatic);
    }

    private void ScreenshotHotkeyBox_KeyDown(object sender, KeyRoutedEventArgs e)
    {
        if (!_recordingScreenshotHotkey)
        {
            return;
        }

        var vk = (uint)e.Key;
        if (vk == (uint)VirtualKey.Escape)
        {
            _recordingScreenshotHotkey = false;
            var current = AppState.SettingsService.Load();
            ScreenshotHotkeyBox.Text = ScreenshotService.FormatHotkey(
                current.ScreenshotHotkeyMods, current.ScreenshotHotkeyVk);
            e.Handled = true;
            return;
        }

        if (IsModifierKey(vk))
        {
            e.Handled = true;
            return;
        }

        var mods = CurrentModifiers();
        if (mods == 0)
        {
            AppState.ShowStatus(Loc.T("Settings_Screenshot_NeedModifier"), InfoBarSeverity.Warning);
            e.Handled = true;
            return;
        }

        _recordingScreenshotHotkey = false;

        var settings = AppState.SettingsService.Load();
        settings.ScreenshotHotkeyMods = mods;
        settings.ScreenshotHotkeyVk = vk;
        AppState.SettingsService.Save(settings);

        ScreenshotHotkeyBox.Text = ScreenshotService.FormatHotkey(mods, vk);

        if (MainWindow.ApplyScreenshotHotkey(settings))
        {
            AppState.ShowStatus(
                Loc.Tf("Settings_Screenshot_Saved_Format", ScreenshotHotkeyBox.Text),
                InfoBarSeverity.Success);
        }

        e.Handled = true;
    }

    private static bool IsModifierKey(uint vk) =>
        vk is 16 or 17 or 18 or 91 or 92 or 160 or 161 or 162 or 163 or 164 or 165;

    private static uint CurrentModifiers()
    {
        var mods = 0u;
        if (IsKeyDown(VirtualKey.Control)) mods |= ScreenshotService.ModControl;
        if (IsKeyDown(VirtualKey.Menu)) mods |= ScreenshotService.ModAlt;
        if (IsKeyDown(VirtualKey.Shift)) mods |= ScreenshotService.ModShift;
        if (IsKeyDown(VirtualKey.LeftWindows) || IsKeyDown(VirtualKey.RightWindows)) mods |= ScreenshotService.ModWin;
        return mods;
    }

    private static bool IsKeyDown(VirtualKey key) =>
        (InputKeyboardSource.GetKeyStateForCurrentThread(key) & CoreVirtualKeyStates.Down) != 0;

    private static ComboBoxItem? FindByTag(ComboBox combo, string tag) =>
        combo.Items
            .OfType<ComboBoxItem>()
            .FirstOrDefault(item => item.Tag is string value &&
                string.Equals(value, tag, StringComparison.OrdinalIgnoreCase));

    private void LanguageComboBox_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (_syncing || (LanguageComboBox.SelectedItem as ComboBoxItem)?.Tag is not string code)
        {
            return;
        }

        Loc.SetLanguage(code);
    }

    /// <summary>兼容旧数据：未知取值一律当作「自动」。</summary>
    private static string NormalizeChatMode(string? mode) => mode switch
    {
        "Web" => "Web",
        "Native" => "Native",
        _ => "Auto"
    };

    private void ChatModeComboBox_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (_syncing || (ChatModeComboBox.SelectedItem as ComboBoxItem)?.Tag is not string mode)
        {
            return;
        }

        var settings = AppState.SettingsService.Load();
        settings.ChatMode = mode;
        AppState.SettingsService.Save(settings);
    }

    private void ThemeComboBox_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (_syncing || (ThemeComboBox.SelectedItem as ComboBoxItem)?.Tag is not string theme)
        {
            return;
        }

        var settings = AppState.SettingsService.Load();
        // 选中「自定义」且此前没挑过颜色时，用当前主题色初始化，避免切换后颜色无处可挑。
        if (string.Equals(theme, "Custom", StringComparison.OrdinalIgnoreCase) &&
            string.IsNullOrWhiteSpace(settings.UiColor))
        {
            var current = AppState.UiColorService.BaseColor;
            settings.UiColor = $"#{current.A:X2}{current.R:X2}{current.G:X2}{current.B:X2}";
        }

        settings.Theme = theme;
        AppState.SettingsService.Save(settings);
        ApplyThemeSettings(settings);
        SettingsSyncService.NotifyChanged();
    }

    /// <summary>套用主题：内容根主题 + 整套 Aurora 换色，并同步主题色控件的显示。</summary>
    private void ApplyThemeSettings(AppSettings settings)
    {
        MainWindow.Instance?.ApplyTheme(UiColorService.ResolveElementTheme(settings.Theme, settings.UiColor));
        AppState.UiColorService.Apply(settings.UiColor, settings.UiColorAnimated, settings.Theme);
        // 玻璃画刷的兜底色跟随深浅主题，主题切换后刷新一次。
        GlassEffectService.Apply(settings);
        UpdateThemeColorControls(settings);
    }

    /// <summary>主题色按钮仅在「自定义」主题下可见；色块跟随当前实际主题色。</summary>
    private void UpdateThemeColorControls(AppSettings settings)
    {
        var color = AppState.UiColorService.BaseColor;
        ThemeColorButton.Visibility = string.Equals(settings.Theme, "Custom", StringComparison.OrdinalIgnoreCase)
            ? Visibility.Visible
            : Visibility.Collapsed;
        ThemeColorSwatch.Background = new SolidColorBrush(color);
        SetThemeColorPickerColor(color);
    }

    /// <summary>设置取色器颜色；期间屏蔽 ColorChanged，避免回写设置。</summary>
    private void SetThemeColorPickerColor(Color color)
    {
        var previous = _syncing;
        _syncing = true;
        try
        {
            ThemeColorPicker.Color = color;
        }
        finally
        {
            _syncing = previous;
        }
    }

    private void ThemeColorPicker_ColorChanged(ColorPicker sender, ColorChangedEventArgs args)
    {
        if (_syncing)
        {
            return;
        }

        var settings = AppState.SettingsService.Load();
        settings.UiColor = $"#{args.NewColor.A:X2}{args.NewColor.R:X2}{args.NewColor.G:X2}{args.NewColor.B:X2}";
        AppState.SettingsService.Save(settings);
        AppState.UiColorService.Apply(settings.UiColor, settings.UiColorAnimated, settings.Theme);
        ThemeColorSwatch.Background = new SolidColorBrush(args.NewColor);
        SettingsSyncService.NotifyChanged();
    }

    private void ResetThemeColorButton_Click(object sender, RoutedEventArgs e)
    {
        var settings = AppState.SettingsService.Load();
        settings.UiColor = null;
        AppState.SettingsService.Save(settings);
        AppState.UiColorService.Apply(settings.UiColor, settings.UiColorAnimated, settings.Theme);
        MainWindow.Instance?.ApplyTheme(UiColorService.ResolveElementTheme(settings.Theme, settings.UiColor));
        UpdateThemeColorControls(settings);
        SettingsSyncService.NotifyChanged();
    }

    // ---------- 液体玻璃 ----------

    private static string NormalizeGlassMaterial(string? material) =>
        string.Equals(material, "Frosted", StringComparison.OrdinalIgnoreCase) ? "Frosted" : "Liquid";

    private void GlassEnabledToggle_Toggled(object sender, RoutedEventArgs e)
    {
        if (_syncing)
        {
            return;
        }

        SaveGlassSettings(settings => settings.GlassEnabled = GlassEnabledToggle.IsOn);
    }

    private void GlassEffectToggle_Toggled(object sender, RoutedEventArgs e)
    {
        if (_syncing)
        {
            return;
        }

        SaveGlassSettings(settings => settings.GlassEffectEnabled = GlassEffectToggle.IsOn);
    }

    private void GlassMaterialComboBox_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (_syncing || (GlassMaterialComboBox.SelectedItem as ComboBoxItem)?.Tag is not string material)
        {
            return;
        }

        SaveGlassSettings(settings => settings.GlassMaterial = NormalizeGlassMaterial(material));
    }

    private void GlassBlurSlider_ValueChanged(object sender, RangeBaseValueChangedEventArgs e)
    {
        if (_syncing)
        {
            return;
        }

        SaveGlassSettings(settings => settings.GlassBlurRadius = Math.Clamp(e.NewValue, 0, 64));
    }

    private void GlassRefractionSlider_ValueChanged(object sender, RangeBaseValueChangedEventArgs e)
    {
        if (_syncing)
        {
            return;
        }

        SaveGlassSettings(settings => settings.GlassRefractionStrength = Math.Clamp(e.NewValue, 0, 128));
    }

    private void GlassDispersionSlider_ValueChanged(object sender, RangeBaseValueChangedEventArgs e)
    {
        if (_syncing)
        {
            return;
        }

        SaveGlassSettings(settings => settings.GlassDispersionStrength = Math.Clamp(e.NewValue, 0, 16));
    }

    private void GlassTintSlider_ValueChanged(object sender, RangeBaseValueChangedEventArgs e)
    {
        if (_syncing)
        {
            return;
        }

        SaveGlassSettings(settings => settings.GlassTintOpacity = Math.Clamp(e.NewValue, 0, 1));
    }

    private void GlassResetButton_Click(object sender, RoutedEventArgs e)
    {
        var settings = AppState.SettingsService.Load();
        settings.GlassBlurRadius = AppSettings.DefaultGlassBlurRadius;
        settings.GlassRefractionStrength = AppSettings.DefaultGlassRefractionStrength;
        settings.GlassDispersionStrength = AppSettings.DefaultGlassDispersionStrength;
        settings.GlassTintOpacity = AppSettings.DefaultGlassTintOpacity;
        AppState.SettingsService.Save(settings);
        GlassEffectService.Apply(settings);

        _syncing = true;
        try
        {
            GlassBlurSlider.Value = settings.GlassBlurRadius;
            GlassRefractionSlider.Value = settings.GlassRefractionStrength;
            GlassDispersionSlider.Value = settings.GlassDispersionStrength;
            GlassTintSlider.Value = settings.GlassTintOpacity;
        }
        finally
        {
            _syncing = false;
        }

        UpdateGlassControls();
        SettingsSyncService.NotifyChanged();
    }

    /// <summary>落盘并即时套用到已挂载的玻璃画刷。</summary>
    private void SaveGlassSettings(Action<AppSettings> mutate)
    {
        var settings = AppState.SettingsService.Load();
        mutate(settings);
        AppState.SettingsService.Save(settings);
        GlassEffectService.Apply(settings);
        UpdateGlassControls();
        SettingsSyncService.NotifyChanged();
    }

    /// <summary>按总开关 / 玻璃效果 / 材质决定各控件是否可用，并提示系统不支持的情况。</summary>
    private void UpdateGlassControls()
    {
        var available = GlassEffectService.IsAvailable;
        var settings = AppState.SettingsService.Load();
        var masterOn = available && settings.GlassEnabled;
        var effectOn = masterOn && settings.GlassEffectEnabled;
        var frosted = string.Equals(NormalizeGlassMaterial(settings.GlassMaterial), "Frosted", StringComparison.Ordinal);

        GlassEnabledToggle.IsEnabled = available;
        GlassEffectToggle.IsEnabled = masterOn;
        GlassMaterialComboBox.IsEnabled = effectOn;
        GlassBlurSlider.IsEnabled = effectOn;
        GlassRefractionSlider.IsEnabled = effectOn && !frosted;
        GlassDispersionSlider.IsEnabled = effectOn && !frosted;
        GlassTintSlider.IsEnabled = effectOn;
        GlassResetButton.IsEnabled = available;

        GlassStatusText.Text = available
            ? string.Empty
            : Loc.T("Settings_Glass_Unsupported");
        GlassStatusText.Visibility = available ? Visibility.Collapsed : Visibility.Visible;
    }

    // ---------- 自定义背景 ----------

    private async void CustomBackgroundToggle_Toggled(object sender, RoutedEventArgs e)
    {
        if (_syncing)
        {
            return;
        }

        var settings = AppState.SettingsService.Load();
        // 打开开关但还没有背景文件：直接拉起选图流程；用户取消就回退开关。
        if (CustomBackgroundToggle.IsOn && AppState.SettingsService.GetCustomBackgroundImagePath(settings) is null)
        {
            if (!await PickAndApplyCustomBackgroundAsync())
            {
                _syncing = true;
                try
                {
                    CustomBackgroundToggle.IsOn = false;
                }
                finally
                {
                    _syncing = false;
                }

                settings.CustomBackgroundEnabled = false;
                AppState.SettingsService.Save(settings);
                MainWindow.Instance?.ApplyCustomBackground(settings);
                UpdateCustomBackgroundControls();
                SettingsSyncService.NotifyChanged();
            }

            return;
        }

        settings.CustomBackgroundEnabled = CustomBackgroundToggle.IsOn;
        AppState.SettingsService.Save(settings);
        MainWindow.Instance?.ApplyCustomBackground(settings);
        UpdateCustomBackgroundControls();
        SettingsSyncService.NotifyChanged();
    }

    private async void ChooseCustomBackgroundButton_Click(object sender, RoutedEventArgs e)
    {
        await PickAndApplyCustomBackgroundAsync();
    }

    /// <summary>选文件 → 导入数据目录 → 落盘设置 → 立刻应用。</summary>
    private async Task<bool> PickAndApplyCustomBackgroundAsync()
    {
        if (_pickingBackground)
        {
            return false;
        }

        _pickingBackground = true;
        UpdateCustomBackgroundControls();
        try
        {
            // 背景同时支持图片与视频，起始位置用「此电脑」而非图片库，选视频时不用手动翻目录。
            var picker = new FileOpenPicker
            {
                SuggestedStartLocation = PickerLocationId.ComputerFolder,
                ViewMode = PickerViewMode.Thumbnail
            };
            foreach (var extension in BackgroundImageExtensions)
            {
                picker.FileTypeFilter.Add(extension);
            }

            WinRT.Interop.InitializeWithWindow.Initialize(picker, MainWindow.Hwnd);
            StorageFile? file;
            try
            {
                file = await picker.PickSingleFileAsync();
            }
            catch (Exception ex)
            {
                AppLog.Error("打开背景图片选择器失败。", ex);
                AppState.ShowStatus(Loc.T("Settings_Background_ChooseFail"), InfoBarSeverity.Error);
                return false;
            }

            if (file is null || string.IsNullOrWhiteSpace(file.Path))
            {
                return false;
            }

            return await ApplyBackgroundFileAsync(file.Path);
        }
        finally
        {
            _pickingBackground = false;
            UpdateCustomBackgroundControls();
        }
    }

    /// <summary>本地文件 → 导入数据目录 → 落盘设置 → 立刻应用。服务器壁纸下载后也走这里。</summary>
    private async Task<bool> ApplyBackgroundFileAsync(string sourcePath)
    {
        string fileName;
        try
        {
            fileName = await Task.Run(() => AppState.SettingsService.ImportCustomBackgroundImage(sourcePath));
        }
        catch (Exception ex)
        {
            AppLog.Error("导入自定义背景失败。", ex);
            AppState.ShowStatus(Loc.T("Settings_Background_ChooseFail"), InfoBarSeverity.Error);
            return false;
        }

        var settings = AppState.SettingsService.Load();
        settings.CustomBackgroundImageFileName = fileName;
        settings.CustomBackgroundEnabled = true;
        settings.CustomBackgroundOpacity = Math.Clamp(CustomBackgroundOpacitySlider.Value, 0.1, 0.9);
        AppState.SettingsService.Save(settings);

        _syncing = true;
        try
        {
            CustomBackgroundToggle.IsOn = true;
            CustomBackgroundOpacitySlider.Value = settings.CustomBackgroundOpacity;
        }
        finally
        {
            _syncing = false;
        }

        MainWindow.Instance?.ApplyCustomBackground(settings);
        AppState.SettingsService.DeleteOtherCustomBackgroundImages(fileName);
        // 服务器壁纸走的是这条路径：这里必须刷新一次，否则透明度滑杆还停留在
        // 「没有背景」时的禁用状态，用户得先关掉再打开开关才能拖。
        UpdateCustomBackgroundControls();
        SettingsSyncService.NotifyChanged(backgroundChanged: true);
        return true;
    }

    /// <summary>下载 / 应用服务器壁纸时的进度遮罩。</summary>
    private void ShowBackgroundProgress(string title, bool indeterminate)
    {
        BackgroundProgressTitle.Text = title;
        BackgroundProgressBar.IsIndeterminate = indeterminate;
        BackgroundProgressBar.Value = 0;
        BackgroundProgressPercent.Text = string.Empty;
        BackgroundProgressOverlay.Visibility = Visibility.Visible;
    }

    private void UpdateBackgroundProgress(double fraction)
    {
        if (!_reportingWallpaperProgress)
        {
            return;
        }

        var percent = Math.Clamp(fraction, 0d, 1d) * 100;
        BackgroundProgressBar.IsIndeterminate = false;
        BackgroundProgressBar.Value = percent;
        BackgroundProgressPercent.Text = $"{percent:0}%";
    }

    private void HideBackgroundProgress()
    {
        _reportingWallpaperProgress = false;
        BackgroundProgressOverlay.Visibility = Visibility.Collapsed;
    }

    /// <summary>从服务端壁纸库挑一张：预览列表 → 下载到临时文件 → 复用本地导入流程。</summary>
    private async void ChooseServerWallpaperButton_Click(object sender, RoutedEventArgs e)
    {
        List<WallpaperItem> items = [];
        ChooseServerWallpaperButton.IsEnabled = false;
        ShowBackgroundProgress(Loc.T("Settings_Background_ServerLoading"), indeterminate: true);
        try
        {
            items = await WallpaperService.ListAsync();
        }
        catch (Exception ex)
        {
            AppLog.Error("获取服务器壁纸列表失败。", ex);
            AppState.ShowStatus(Loc.T("Settings_Background_ServerFail"), InfoBarSeverity.Error);
            return;
        }
        finally
        {
            HideBackgroundProgress();
            ChooseServerWallpaperButton.IsEnabled = true;
        }

        if (items.Count == 0)
        {
            var empty = new ContentDialog
            {
                Title = Loc.T("Settings_Background_Server"),
                Content = Loc.T("Settings_Background_ServerEmpty"),
                CloseButtonText = Loc.T("Common_Confirm"),
                XamlRoot = XamlRoot
            };
            await empty.ShowAsync();
            return;
        }

        var grid = new GridView
        {
            SelectionMode = ListViewSelectionMode.Single,
            Height = 430,
            HorizontalAlignment = HorizontalAlignment.Stretch,
        };
        foreach (var item in items)
        {
            // 直接看图选：不显示名字，缩略图铺满
            var panel = new StackPanel { Width = 240 };
            panel.Children.Add(new Border
            {
                CornerRadius = new CornerRadius(8),
                Height = 135,
                Child = new Image
                {
                    Stretch = Stretch.UniformToFill,
                    Source = new BitmapImage(new Uri(item.FullUrl))
                }
            });
            grid.Items.Add(new GridViewItem { Content = panel, Tag = item });
        }
        if (grid.Items.Count > 0)
        {
            grid.SelectedIndex = 0;
        }

        var dialog = new ContentDialog
        {
            Title = Loc.T("Settings_Background_Server"),
            Content = grid,
            PrimaryButtonText = Loc.T("Settings_Background_Apply"),
            CloseButtonText = Loc.T("Common_Cancel"),
            DefaultButton = ContentDialogButton.Primary,
            MaxWidth = 880,
            XamlRoot = XamlRoot
        };
        // ContentDialog 模板自身用主题资源限宽（默认 548），只设 MaxWidth 会被裁掉第三列。
        dialog.Resources["ContentDialogMaxWidth"] = 880d;
        if (await dialog.ShowAsync() != ContentDialogResult.Primary ||
            grid.SelectedItem is not GridViewItem { Tag: WallpaperItem picked })
        {
            return;
        }

        string? tempPath = null;
        ChooseServerWallpaperButton.IsEnabled = false;
        ShowBackgroundProgress(Loc.T("Settings_Background_ServerDownloading"), indeterminate: true);
        _reportingWallpaperProgress = true;
        try
        {
            var progress = new Progress<double>(UpdateBackgroundProgress);
            tempPath = await WallpaperService.DownloadAsync(picked, progress);

            // 下载完切「应用」状态：导入 / 转码大图或视频还要一点时间
            _reportingWallpaperProgress = false;
            BackgroundProgressTitle.Text = Loc.T("Settings_Background_ServerApplying");
            BackgroundProgressBar.IsIndeterminate = true;
            BackgroundProgressPercent.Text = string.Empty;
            await ApplyBackgroundFileAsync(tempPath);
        }
        catch (Exception ex)
        {
            AppLog.Error("下载服务器壁纸失败。", ex);
            AppState.ShowStatus(Loc.T("Settings_Background_ServerFail"), InfoBarSeverity.Error);
        }
        finally
        {
            HideBackgroundProgress();
            ChooseServerWallpaperButton.IsEnabled = true;
            if (tempPath is not null)
            {
                try
                {
                    File.Delete(tempPath);
                }
                catch
                {
                    // 临时文件删不掉不影响已导入的背景
                }
            }
        }
    }

    private void ClearCustomBackgroundButton_Click(object sender, RoutedEventArgs e)
    {
        var settings = AppState.SettingsService.Load();
        settings.CustomBackgroundEnabled = false;
        settings.CustomBackgroundImageFileName = null;
        AppState.SettingsService.Save(settings);
        MainWindow.Instance?.ApplyCustomBackground(settings);
        AppState.SettingsService.DeleteCustomBackgroundImages();

        _syncing = true;
        try
        {
            CustomBackgroundToggle.IsOn = false;
        }
        finally
        {
            _syncing = false;
        }

        UpdateCustomBackgroundControls();
    }

    private void CustomBackgroundOpacitySlider_ValueChanged(object sender, RangeBaseValueChangedEventArgs e)
    {
        if (_syncing)
        {
            return;
        }

        var settings = AppState.SettingsService.Load();
        settings.CustomBackgroundOpacity = Math.Clamp(e.NewValue, 0.1, 0.9);
        AppState.SettingsService.Save(settings);
        if (settings.CustomBackgroundEnabled)
        {
            MainWindow.Instance?.ApplyCustomBackground(settings);
        }
        SettingsSyncService.NotifyChanged();
    }

    private void ResetCustomBackgroundOpacityButton_Click(object sender, RoutedEventArgs e)
    {
        var settings = AppState.SettingsService.Load();
        settings.CustomBackgroundOpacity = AppSettings.DefaultCustomBackgroundOpacity;
        AppState.SettingsService.Save(settings);

        _syncing = true;
        try
        {
            CustomBackgroundOpacitySlider.Value = AppSettings.DefaultCustomBackgroundOpacity;
        }
        finally
        {
            _syncing = false;
        }

        if (settings.CustomBackgroundEnabled)
        {
            MainWindow.Instance?.ApplyCustomBackground(settings);
        }
        SettingsSyncService.NotifyChanged();
    }

    /// <summary>刷新背景卡片的文件状态文案与按钮可用性。</summary>
    private void UpdateCustomBackgroundControls()
    {
        var settings = AppState.SettingsService.Load();
        var hasImage = AppState.SettingsService.GetCustomBackgroundImagePath(settings) is not null;
        CustomBackgroundFileNameText.Text = Loc.T(hasImage
            ? "Settings_Background_Selected"
            : "Settings_Background_None");
        ChooseCustomBackgroundButton.IsEnabled = !_pickingBackground;
        ClearCustomBackgroundButton.IsEnabled = hasImage && !_pickingBackground;
        CustomBackgroundOpacitySlider.IsEnabled = hasImage && CustomBackgroundToggle.IsOn;
        ResetCustomBackgroundOpacityButton.IsEnabled = hasImage && CustomBackgroundToggle.IsOn;
    }

    /// <summary>手动更改上号使用的 Steam 安装目录（多 Steam 时指定要用哪一个）。选择器+校验+持久化都在协调器里。</summary>
    private async void ChangeSteamPathButton_Click(object sender, RoutedEventArgs e)
    {
        if (await SteamPathCoordinator.PickAndPersistManuallyAsync())
        {
            UpdateSteamPathText();
            AppState.ShowStatus(Loc.T("Settings_SteamPath_Changed"), InfoBarSeverity.Success);
        }
    }


    private async void ChatSyncButton_Click(object sender, RoutedEventArgs e)
    {
        if (SessionState.Offline || string.IsNullOrWhiteSpace(SessionState.Token))
        {
            AppState.ShowStatus(Loc.T("Settings_ChatSync_OnlineOnly"), InfoBarSeverity.Warning);
            return;
        }

        ChatSyncButton.IsEnabled = false;
        AppState.ShowStatus(Loc.T("Settings_ChatSync_Pushing"), InfoBarSeverity.Informational);
        try
        {
            // 先拉起本地网关，否则读不到 /api/sync/pending
            if (!await GatewayLauncher.EnsureStartedAsync(SessionState.Nickname))
            {
                AppState.ShowStatus(Loc.T("Settings_ChatSync_GatewayFail"), InfoBarSeverity.Error);
                return;
            }
            var (ok, pushed, msg) = await new SyncService().TrySyncAsync();
            if (ok && pushed > 0)
            {
                AppState.ShowStatus(Loc.Tf("Settings_ChatSync_Success_Format", pushed), InfoBarSeverity.Success);
            }
            else if (ok && pushed == 0)
            {
                AppState.ShowStatus(Loc.T("Settings_ChatSync_Nothing"), InfoBarSeverity.Informational);
            }
            else
            {
                AppState.ShowStatus(Loc.Tf("Settings_ChatSync_Fail_Format", msg ?? "unknown"), InfoBarSeverity.Error);
            }
        }
        catch (Exception ex)
        {
            AppState.ShowStatus(Loc.Tf("Settings_ChatSync_Fail_Format", ex.Message), InfoBarSeverity.Error);
        }
        finally
        {
            ChatSyncButton.IsEnabled = true;
        }
    }

    private void OpenDataFolderButton_Click(object sender, RoutedEventArgs e)
    {
        var folder = AppState.SettingsService.AppFolderPath;
        try
        {
            Directory.CreateDirectory(folder);
            // explorer.exe 接受目录路径作参数直接打开资源管理器；比 ShellExecute 文件夹更稳。
            Process.Start(new ProcessStartInfo("explorer.exe", $"\"{folder}\"") { UseShellExecute = true });
        }
        catch (Exception ex)
        {
            AppLog.Error("打开数据目录失败。", ex);
            AppState.ShowStatus(Loc.T("Settings_Data_OpenFail"), InfoBarSeverity.Error);
        }
    }

    // ---------------- 通知与调试 ----------------

    private static readonly string[] NotifyModes = ["auto", "inapp", "system", "off"];

    private void BuildNotifyModeItems(string? mode)
    {
        var index = Array.IndexOf(NotifyModes, mode ?? "auto");
        if (index < 0)
        {
            index = 0;
        }

        var wasSyncing = _syncing;
        _syncing = true;
        try
        {
            NotifyModeBox.Items.Clear();
            NotifyModeBox.Items.Add(Loc.T("Settings_Notify_Mode_Auto"));
            NotifyModeBox.Items.Add(Loc.T("Settings_Notify_Mode_InApp"));
            NotifyModeBox.Items.Add(Loc.T("Settings_Notify_Mode_System"));
            NotifyModeBox.Items.Add(Loc.T("Settings_Notify_Mode_Off"));
            NotifyModeBox.SelectedIndex = index;
        }
        finally
        {
            _syncing = wasSyncing;
        }
    }

    private void NotifyModeBox_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (_syncing || NotifyModeBox.SelectedIndex < 0)
        {
            return;
        }

        var mode = NotifyModes[Math.Clamp(NotifyModeBox.SelectedIndex, 0, NotifyModes.Length - 1)];
        var settings = AppState.SettingsService.Load();
        if (string.Equals(settings.NotificationMode, mode, StringComparison.Ordinal))
        {
            return;
        }

        settings.NotificationMode = mode;
        AppState.SettingsService.Save(settings);
        NotificationService.ReloadChannel();
        AppLog.Debug($"通知方式改为 {mode}");
        RefreshNotifyDiagnostics();
    }

    private void IslandDurationBox_ValueChanged(NumberBox sender, NumberBoxValueChangedEventArgs args)
    {
        if (_syncing || double.IsNaN(args.NewValue))
        {
            return;
        }

        var seconds = (int)Math.Clamp(Math.Round(args.NewValue), 1, 30);
        var settings = AppState.SettingsService.Load();
        if (settings.IslandDurationSeconds == seconds)
        {
            return;
        }

        settings.IslandDurationSeconds = seconds;
        AppState.SettingsService.Save(settings);
        AppLog.Debug($"灵动岛停留时长改为 {seconds} 秒");
    }

    // 自检：立刻弹一条测试通知，并把两条通道的实际状态写在下方，便于用户直接回传。
    private void NotifyTestButton_Click(object sender, RoutedEventArgs e)
    {
        var diag = NotificationService.Test();
        NotifyDiagText.Text = diag;
        AppState.ShowStatus(Loc.T("Settings_Notify_TestDone"), InfoBarSeverity.Informational);
    }

    private void DebugModeSwitch_Toggled(object sender, RoutedEventArgs e)
    {
        if (_syncing)
        {
            return;
        }

        var enabled = DebugModeSwitch.IsOn;
        var settings = AppState.SettingsService.Load();
        if (settings.DebugMode == enabled)
        {
            return;
        }

        settings.DebugMode = enabled;
        AppState.SettingsService.Save(settings);
        AppLog.SetDebugEnabled(enabled);
        RefreshNotifyDiagnostics();
    }

    private void OpenLogFolderButton_Click(object sender, RoutedEventArgs e)
    {
        try
        {
            var file = AppLog.LogFilePath;
            var folder = Path.GetDirectoryName(file);
            Directory.CreateDirectory(folder!);

            // 日志已存在就选中它，否则只打开目录。
            var args = File.Exists(file) ? $"/select,\"{file}\"" : $"\"{folder}\"";
            Process.Start(new ProcessStartInfo("explorer.exe", args) { UseShellExecute = true });
        }
        catch (Exception ex)
        {
            AppLog.Error("打开日志目录失败。", ex);
            AppState.ShowStatus(Loc.T("Settings_Debug_OpenLogFail"), InfoBarSeverity.Error);
        }
    }

    private void RefreshNotifyDiagnostics()
    {
        if (NotifyDiagText is null)
        {
            return;
        }

        try
        {
            NotifyDiagText.Text = NotificationService.Describe();
        }
        catch (Exception ex)
        {
            NotifyDiagText.Text = ex.Message;
        }
    }
}

/// <summary>设置页「更新镜像源」列表行：URL + 最近一次测速延迟。</summary>
public sealed class MirrorRow : INotifyPropertyChanged
{
    private long? _latencyMs;
    private bool _tested;

    public string Url { get; init; } = string.Empty;

    /// <summary>测速延迟（毫秒）；null 表示不可达。</summary>
    public long? LatencyMs => _latencyMs;

    /// <summary>是否已测过速（未测时右侧不显示延迟文本）。</summary>
    public bool Tested => _tested;

    public string LatencyText => !_tested
        ? string.Empty
        : _latencyMs is { } ms
            ? Loc.Tf("Settings_Mirror_Latency_Format", ms)
            : Loc.T("Settings_Mirror_Unreachable");

    public void SetLatency(long? latencyMs)
    {
        _latencyMs = latencyMs;
        _tested = true;
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(LatencyMs)));
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(Tested)));
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(LatencyText)));
    }

    public event PropertyChangedEventHandler? PropertyChanged;
}
