using System.Diagnostics;
using System.Runtime.CompilerServices;
using System.Runtime.InteropServices;
using Microsoft.UI.Composition.SystemBackdrops;
using Microsoft.UI.Windowing;
using Microsoft.UI.Dispatching;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using Microsoft.UI.Xaml.Media.Imaging;
using SteamEyaWinUI.Localization;
using SteamEyaWinUI.Models;
using SteamEyaWinUI.Pages;
using SteamEyaWinUI.Services;
using Windows.Graphics;
using Windows.Media.Core;
using Windows.Media.Playback;

namespace SteamEyaWinUI;

public sealed partial class MainWindow : Window
{
    private const int InitialWindowWidth = 1280;
    private const int InitialWindowHeight = 860;
    private const int MinWindowWidth = 1180;
    private const int MinWindowHeight = 780;
    private const uint WmGetMinMaxInfo = 0x0024;
    private const uint WmHotkey = 0x0312;
    private const nuint WindowSubclassId = 1;

    private static nint s_hwnd;

    // Informational/Success 状态若干秒后自动收起；Warning/Error 常驻，直到被替换或用户手动关闭。
    private static readonly TimeSpan StatusAutoDismissDelay = TimeSpan.FromSeconds(6);
    private readonly DispatcherQueueTimer _statusDismissTimer;

    public static MainWindow? Instance { get; private set; }

    // 关闭确认：_exiting 用于区分「用户确认退出」与「点了 X 但被拦下来询问」。
    private bool _exiting;
    private bool _closeDialogOpen;

    // 通知点击跳转防重入：灵动岛淡出期间仍可再点，重复导航会让页面初始化重入。
    private int _notificationClickBusy;

    /// <summary>主窗口句柄，供文件/目录选择器等 WinRT 互操作（InitializeWithWindow）使用；在 ConfigureWindowSize 中赋值。</summary>
    public static nint Hwnd => s_hwnd;

    /// <summary>主窗口当前是否处于激活（前台）状态：聊天室据此判断是否需要弹系统通知/闪任务栏。</summary>
    public static bool IsActive { get; private set; } = true;

    public MainWindow()
    {
        Instance = this;

        InitializeComponent();

        // 无极域版：菜单栏不显示「小工具」（该页承载极域注入、老板键与伪装全屏热键）。
        if (AppEdition.IsNoJiYu)
        {
            RootNavigationView.MenuItems.Remove(ToolsNavItem);
        }

        EnableNavItemMotion();

        // 主界面首次出现时整窗淡入；系统关闭「动画效果」时直接显示。
        if (Motion.AnimationsEnabled)
        {
            RootLayoutGrid.Opacity = 0;
            RootLayoutGrid.Loaded += OnRootLayoutFirstLoaded;
        }

        Activated += (_, e) => IsActive = e.WindowActivationState != WindowActivationState.Deactivated;

        // 背景视频的播放器：MediaPlayerElement.MediaPlayer 只读，必须显式创建再 SetMediaPlayer，
        // 否则永远是 null、视频背景播不出来。
        _backgroundPlayer = new MediaPlayer
        {
            IsLoopingEnabled = true,
            IsMuted = true
        };
        CustomBackgroundMedia.SetMediaPlayer(_backgroundPlayer);

        // 通知需要回到 UI 线程，这里把窗口的派发器交给常驻聊天服务。
        ChatHub.AttachUi(DispatcherQueue);
        // 系统通知：注入 UI 派发器、确保注册，并接管「点击通知 → 跳到对应聊天房间」。
        NotificationService.SetUiDispatcher(DispatcherQueue);
        NotificationService.Initialize();
        NotificationService.Invoked += OnNotificationInvoked;

        // 关窗口时：停背景视频释放解码器与文件句柄；断开常驻聊天；
        // 结束本机拉起的网关 / 云游戏引擎（含 PyInstaller onefile 派生的子进程与浏览器驱动），避免残留。
        Closed += (_, _) =>
        {
            _tipTimer?.Stop();
            StopBackgroundVideo();
            NetworkModeService.Stop();
            ChatHub.Shutdown();
            IslandService.Stop();
            EngineLauncher.Stop();
            GatewayLauncher.Stop();

            // 极域助手：勾选「退出时一并结束」就先分离注入再退出，否则让它继续在后台运行。
            if (!AppEdition.IsNoJiYu)
            {
                JiYuService.UnregisterHotkeys();
                if (AppState.SettingsService.Load().JiYuCloseWithApp)
                {
                    JiYuService.Stop();
                }
            }
        };

        StartTipBubble();

        // 背景层按系统能力挑：Windows 11 用 Mica；Windows 10 没有 Mica（设了会让边框/内容缝隙透出黑色，
        // 表现为四周黑边），退一档到桌面亚克力；都不可用就不设背景层，由根 Grid 的渐变兜底。
        SystemBackdrop = MicaController.IsSupported()
            ? new MicaBackdrop()
            : DesktopAcrylicController.IsSupported()
                ? new DesktopAcrylicBackdrop()
                : null;
        ExtendsContentIntoTitleBar = true;
        SetTitleBar(AppTitleBar);
        SetWindowIcon();
        TitleVersionText.Text = $"v{UpdateService.CurrentVersion}";

        var startupSettings = AppState.SettingsService.Load();
        ApplyTheme(UiColorService.ResolveElementTheme(startupSettings.Theme, startupSettings.UiColor));
        ApplyCustomBackground(startupSettings);
        RefreshNavText();
        Loc.LanguageChanged += RefreshNavText;

        _statusDismissTimer = DispatcherQueue.CreateTimer();
        _statusDismissTimer.Interval = StatusAutoDismissDelay;
        _statusDismissTimer.IsRepeating = false;
        _statusDismissTimer.Tick += (_, _) => StatusInfoBar.IsOpen = false;

        AppState.StatusReporter = ShowStatus;
        AppState.BusyChanged += OnBusyChanged;

        // 在线/离线模式控制器：30 秒探测 + 自动/手动切换；无凭据切在线时由主窗口弹登录框。
        NetworkModeService.Start(DispatcherQueue, PromptOnlineLoginAsync);
        SessionState.ModeChanged += OnSessionModeChanged;

        ConfigureWindowSize();

        // 截图全局热键：必须等 hwnd 就绪后再注册（失败说明被其它程序占用，状态栏会提示）。
        ApplyScreenshotHotkey(startupSettings);
        // 极域相关的两个热键：伪装全屏（默认 Ctrl+Shift+F）与老板键（默认 Ctrl+Alt+B）。
        ApplyJiYuHotkeys(startupSettings);

        // 关闭拦截：先问「隐藏到托盘还是退出」，再决定是否真的关窗。
        AppWindow.Closing += OnAppWindowClosing;

        ApplyAccessMode();

        // 首次启动即解析并持久化 Steam 安装路径（之后上号直接复用，不再每次探测）。
        // 等内容进入可视树（XamlRoot 就绪）后再跑，检测失败才需要弹框。
        RootNavigationView.Loaded += OnRootNavigationViewLoaded;
        // 界面进入可视树（XamlRoot 就绪）后再检查更新并弹「检测到新版本」。
        RootNavigationView.Loaded += (_, _) => _ = RunStartupUpdateCheckAsync();

        // 在线状态下：把离线期间产生的聊天记录幂等同步到服务器。
        if (!SessionState.Offline)
        {
            _ = RunStartupSyncAsync();
            // 已登录（有免登令牌）时，启动即拉取跟随账号的个性化设置。
            _ = SettingsSyncService.PullAsync();
        }

        // 「在玩 Steam」客户端心跳（服务端 Steam API 的兜底，退出 Steam 后 90 秒内消失）
        PresenceService.Start();
    }

    /// <summary>按在线/离线模式决定可用导航项。设置页在离线模式下也保留，作为运行模式切换入口。</summary>
    private void ApplyAccessMode()
    {
        var offline = SessionState.Offline;
        LoginNavItem.Visibility = offline ? Visibility.Collapsed : Visibility.Visible;
        CloudGameNavItem.Visibility = offline ? Visibility.Collapsed : Visibility.Visible;
        CachedAccountsNavItem.Visibility = offline ? Visibility.Collapsed : Visibility.Visible;
        CloudSaveNavItem.Visibility = offline ? Visibility.Collapsed : Visibility.Visible;
        AboutNavItem.Visibility = offline ? Visibility.Collapsed : Visibility.Visible;

        if (offline)
        {
            // 当前页在离线模式下仍可用就保持（例如设置页/聊天室/局域网互传），否则回聊天室。
            if (!IsOfflineAllowedPage(ContentFrame.CurrentSourcePageType))
            {
                RootNavigationView.SelectedItem = ChatNavItem;
            }
        }
        else if (ContentFrame.CurrentSourcePageType is null)
        {
            // 首次构建尚未导航时默认进登录页；运行中切回在线则保持当前页面。
            RootNavigationView.SelectedItem = LoginNavItem;
        }
    }

    private static bool IsOfflineAllowedPage(Type? page) =>
        page == typeof(ChatPage) || page == typeof(SettingsPage) || page == typeof(ToolsPage) ||
        page == typeof(LanTransferPage) || page == typeof(LibraryPage) || page == typeof(ToolboxPage);

    private void OnSessionModeChanged()
    {
        if (!DispatcherQueue.HasThreadAccess)
        {
            DispatcherQueue.TryEnqueue(ApplyAccessMode);
            return;
        }
        ApplyAccessMode();
    }

    /// <summary>切在线但无可用凭据时弹登录框；取消返回 null，由控制器保持离线。</summary>
    private async Task<(string Username, string Password)?> PromptOnlineLoginAsync()
    {
        try
        {
            // 启动瞬间窗口可能还没进入可视树（XamlRoot 未就绪），稍等它就绪再弹框。
            for (var i = 0; i < 10 && (Content is null || Content.XamlRoot is null); i++)
            {
                await Task.Delay(500);
            }
            if (Content is null || Content.XamlRoot is null)
            {
                return null;
            }

            var remembered = new RememberCredentialStore().Load();
            var userBox = new TextBox
            {
                Header = Loc.T("Mode_Login_Username"),
                Text = remembered?.Username ?? SessionState.Username
            };
            var passBox = new PasswordBox { Header = Loc.T("Mode_Login_Password") };

            var panel = new StackPanel { Spacing = 10 };
            panel.Children.Add(new TextBlock
            {
                Text = Loc.T("Mode_Login_Desc"),
                TextWrapping = TextWrapping.Wrap,
                Foreground = (Brush)Application.Current.Resources["TextFillColorSecondaryBrush"]
            });
            panel.Children.Add(userBox);
            panel.Children.Add(passBox);

            var dialog = new ContentDialog
            {
                XamlRoot = Content.XamlRoot,
                Title = Loc.T("Mode_Login_Title"),
                Content = panel,
                PrimaryButtonText = Loc.T("Mode_Login_Confirm"),
                CloseButtonText = Loc.T("Common_Cancel"),
                DefaultButton = ContentDialogButton.Primary
            };

            if (await dialog.ShowAsync() != ContentDialogResult.Primary)
            {
                return null;
            }

            var username = userBox.Text.Trim();
            var password = passBox.Password;
            if (username.Length == 0 || password.Length == 0)
            {
                ShowStatus(Loc.T("Mode_Login_Empty"), InfoBarSeverity.Warning);
                return null;
            }
            return (username, password);
        }
        catch (Exception ex)
        {
            AppLog.Warn($"弹出在线登录框失败：{ex.Message}");
            return null;
        }
    }

    private async Task RunStartupSyncAsync()
    {
        // 启动（在线）时把离线期间产生的记录同步到远端；运行中模式切换后的同步由控制器统一处理。
        await NetworkModeService.SyncPendingAsync();
    }

    // 启动时静默解析 Steam 路径：只做自动探测并持久化，不再弹「未找到 Steam」对话框
    // （需要手动指定时，用户可在设置页 → Steam 安装路径里更改）。
    private async void OnRootNavigationViewLoaded(object sender, RoutedEventArgs e)
    {
        RootNavigationView.Loaded -= OnRootNavigationViewLoaded;
        try
        {
            await Task.Run(SteamPathCoordinator.TryResolveInstallPath);
        }
        catch (Exception ex)
        {
            AppLog.Error("启动时解析 Steam 安装路径失败。", ex);
        }
    }

    // ---------------- 检查更新（自建更新源） ----------------

    /// <summary>启动时自动检查更新；发现新版本弹「检测到新版本」。离线模式跳过。</summary>
    private async Task RunStartupUpdateCheckAsync()
    {
        if (SessionState.Offline)
        {
            return;
        }

        try
        {
            await AppState.CheckForUpdatesAsync(isAutomatic: true);
            if (AppState.LatestUpdate is { HasUpdate: true } info)
            {
                await ShowUpdateDialogAsync(info);
            }
        }
        catch (Exception ex)
        {
            AppLog.Warn($"启动检查更新失败：{ex.Message}");
        }
    }

    /// <summary>「检测到新版本」对话框：更新内容 / 版本号 / 文件大小 / 更新时间 + 立即更新 / 下次再说。</summary>
    private async Task ShowUpdateDialogAsync(AppUpdateInfo info)
    {
        var panel = new StackPanel { Spacing = 8 };
        panel.Children.Add(new TextBlock
        {
            Text = Loc.Tf("Update_Dialog_Version_Format", info.Version),
            Style = (Style)Application.Current.Resources["BodyStrongTextBlockStyle"]
        });
        if (!string.IsNullOrWhiteSpace(info.Notes))
        {
            panel.Children.Add(new TextBlock { Text = info.Notes, TextWrapping = TextWrapping.Wrap });
        }
        // 服务端没返回包大小/发布时间时，不显示这两行，避免出现「0 B / --」。
        if (info.FileSize > 0)
        {
            panel.Children.Add(new TextBlock
            {
                Text = Loc.Tf("Update_Dialog_Size_Format", UpdateFlow.FormatBytes(info.FileSize)),
                Foreground = (Brush)Application.Current.Resources["TextFillColorSecondaryBrush"]
            });
        }
        if (info.UpdatedAt > 0)
        {
            panel.Children.Add(new TextBlock
            {
                Text = Loc.Tf("Update_Dialog_Time_Format", UpdateFlow.FormatTime(info.UpdatedAt)),
                Foreground = (Brush)Application.Current.Resources["TextFillColorSecondaryBrush"]
            });
        }

        var dialog = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = Loc.T("Update_Dialog_Title"),
            Content = new ScrollViewer { Content = panel, MaxHeight = 360 },
            PrimaryButtonText = Loc.T("Update_Dialog_Now"),
            CloseButtonText = Loc.T("Update_Dialog_Later"),
            DefaultButton = ContentDialogButton.Primary
        };

        if (await dialog.ShowAsync() == ContentDialogResult.Primary)
        {
            await UpdateFlow.StartAsync(info, Close);
        }
    }

    /// <summary>注册/重注册截图热键；设置页改键后也走这里。</summary>
    internal static bool ApplyScreenshotHotkey(AppSettings settings)
    {
        if (s_hwnd == 0)
        {
            return false;
        }

        var ok = ScreenshotService.RegisterHotkey(
            s_hwnd, settings.ScreenshotHotkeyMods, settings.ScreenshotHotkeyVk);

        if (!ok)
        {
            Instance?.ShowStatus(Loc.T("Screenshot_Hotkey_Conflict"), InfoBarSeverity.Warning);
        }

        return ok;
    }

    /// <summary>注册/重注册极域相关热键；「小工具」页改键后也走这里。无极域版不注册。</summary>
    internal static (bool BossOk, bool FullscreenOk) ApplyJiYuHotkeys(AppSettings settings)
    {
        if (AppEdition.IsNoJiYu || s_hwnd == 0)
        {
            return (false, false);
        }

        JiYuService.ApplyHotkeys(s_hwnd, settings, out var bossOk, out var fullscreenOk);

        // 失败通常是热键被其它程序占用，或与截图/另一极域热键冲突，明确提示一下。
        if (!bossOk && settings.JiYuBossKeyEnabled)
        {
            Instance?.ShowStatus(Loc.T("Tools_Hotkey_BossConflict"), InfoBarSeverity.Warning);
        }

        if (!fullscreenOk && settings.JiYuFullscreenHotkeyEnabled)
        {
            Instance?.ShowStatus(Loc.T("Tools_Hotkey_FullConflict"), InfoBarSeverity.Warning);
        }

        return (bossOk, fullscreenOk);
    }

    // ---------------- 关闭确认与托盘 ----------------

    private static bool IsExitAction(string? action) =>
        string.Equals(action, "exit", StringComparison.OrdinalIgnoreCase);

    private async void OnAppWindowClosing(AppWindow sender, AppWindowClosingEventArgs args)
    {
        if (_exiting)
        {
            return;
        }

        // 先无条件取消，等用户选完再决定是否真的 Close()。
        args.Cancel = true;

        if (_closeDialogOpen)
        {
            return;
        }

        _closeDialogOpen = true;
        try
        {
            var settings = AppState.SettingsService.Load();

            if (settings.RememberCloseAction)
            {
                if (IsExitAction(settings.CloseAction))
                {
                    ExitFromTray();
                }
                else
                {
                    HideToTray();
                }

                return;
            }

            var (action, remember) = await ShowCloseDialogAsync(settings);
            if (action is null)
            {
                return;   // 用户点了取消
            }

            if (remember)
            {
                settings.RememberCloseAction = true;
                settings.CloseAction = action;
                AppState.SettingsService.Save(settings);
            }

            if (IsExitAction(action))
            {
                ExitFromTray();
            }
            else
            {
                HideToTray();
            }
        }
        catch (Exception ex)
        {
            AppLog.Error("处理关闭确认失败。", ex);
        }
        finally
        {
            _closeDialogOpen = false;
        }
    }

    private async Task<(string? Action, bool Remember)> ShowCloseDialogAsync(AppSettings settings)
    {
        var options = new RadioButtons { MaxColumns = 1 };
        options.Items.Add(Loc.T("Close_Tray"));
        options.Items.Add(Loc.T("Close_Exit"));
        options.SelectedIndex = IsExitAction(settings.CloseAction) ? 1 : 0;

        var remember = new CheckBox
        {
            Content = Loc.T("Close_Remember"),
            IsChecked = settings.RememberCloseAction
        };

        var panel = new StackPanel { Spacing = 14 };
        panel.Children.Add(options);
        panel.Children.Add(remember);

        var dialog = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = Loc.T("Close_Title"),
            Content = panel,
            PrimaryButtonText = Loc.T("Common_Confirm"),
            CloseButtonText = Loc.T("Common_Cancel"),
            DefaultButton = ContentDialogButton.Primary
        };

        var result = await dialog.ShowAsync();
        if (result != ContentDialogResult.Primary)
        {
            return (null, false);
        }

        return (options.SelectedIndex == 1 ? "exit" : "tray", remember.IsChecked == true);
    }

    private void HideToTray()
    {
        TrayIconService.Show(s_hwnd, Loc.T("Tray_Tip"));
        AppWindow.Hide();
    }

    /// <summary>
    /// 老板键的完整动作：把当前广播窗口拉成全屏并激活，勾了「同时隐藏茶π」就把本窗口收进托盘。
    /// 热键与「小工具」页的测试按钮共用同一条路径。
    /// </summary>
    internal static bool PerformBossKey()
    {
        if (!JiYuService.TriggerBossKey())
        {
            return false;
        }
        if (AppState.SettingsService.Load().JiYuBossKeyHideWindows)
        {
            Instance?.HideToTray();
        }
        return true;
    }

    internal void RestoreFromTray()
    {
        try
        {
            AppWindow.Show();
            Activate();
            TrayIconService.Hide(s_hwnd);
            SetForegroundWindow(s_hwnd);
        }
        catch (Exception ex)
        {
            AppLog.Warn($"从托盘恢复窗口失败：{ex.Message}");
        }
    }

    internal void ExitFromTray()
    {
        _exiting = true;
        ToastWindow.CloseAll();
        TrayIconService.Hide(s_hwnd);
        Close();
    }

    public void ShowStatus(string message, InfoBarSeverity severity)
    {
        // 状态可能来自后台线程（如登录后的 CS2 云推送进度），统一封送到 UI 线程。
        if (!DispatcherQueue.HasThreadAccess)
        {
            DispatcherQueue.TryEnqueue(() => ShowStatus(message, severity));
            return;
        }

        StatusInfoBar.Message = message;
        StatusInfoBar.Severity = severity;
        StatusInfoBar.IsOpen = true;

        _statusDismissTimer.Stop();
        if (severity is InfoBarSeverity.Informational or InfoBarSeverity.Success)
        {
            _statusDismissTimer.Start();
        }
    }

    private void RootNavigationView_SelectionChanged(
        NavigationView sender,
        NavigationViewSelectionChangedEventArgs args)
    {
        if (args.SelectedItemContainer?.Tag is string pageName)
        {
            NavigateTo(pageName);
        }

        // 选中项图标做一次短促回弹，配合模板自带的指示条动画，弱化「瞬间跳转」的割裂感。
        if (args.SelectedItemContainer is NavigationViewItem item)
        {
            Motion.Pulse(item.Icon as FrameworkElement);
        }
    }

    /// <summary>供其它页面跳转到百宝箱（资源库的「下载列表」按钮用）。</summary>
    internal void NavigateToToolbox()
    {
        try
        {
            RootNavigationView.SelectedItem = ToolboxNavItem;
        }
        catch (Exception ex)
        {
            AppLog.Warn($"跳转百宝箱失败：{ex.Message}");
        }
    }

    private void NavigateTo(string pageName)
    {
        // 无极域版没有「小工具」入口，任何途径（含历史状态）都不再跳转过去。
        if (AppEdition.IsNoJiYu && pageName == "tools")
        {
            return;
        }

        var pageType = pageName switch
        {
            "cloudGame" => typeof(CloudGamePage),
            "chat" => typeof(ChatPage),
            "groupFiles" => typeof(GroupFilesPage),
            "library" => typeof(LibraryPage),
            "toolbox" => typeof(ToolboxPage),
            "cachedAccounts" => typeof(CachedAccountsPage),
            "cloudSave" => typeof(CloudSavePage),
            "lanTransfer" => typeof(LanTransferPage),
            "tools" => typeof(ToolsPage),
            "settings" => typeof(SettingsPage),
            "about" => typeof(AboutPage),
            _ => typeof(LoginPage)
        };

        if (ContentFrame.CurrentSourcePageType != pageType)
        {
            // 菜单切换：新页面从右侧滑入并淡入；系统关闭动画时改为瞬时切换。
            NavigationTransitionInfo transition = Motion.AnimationsEnabled
                ? new SlideNavigationTransitionInfo { Effect = SlideNavigationTransitionEffect.FromRight }
                : new SuppressNavigationTransitionInfo();
            ContentFrame.Navigate(pageType, null, transition);
            ContentFrame.BackStack.Clear();
        }
    }

    /// <summary>主界面首帧就绪后整窗淡入，与登录卡片的淡出衔接。</summary>
    private void OnRootLayoutFirstLoaded(object sender, RoutedEventArgs e)
    {
        RootLayoutGrid.Loaded -= OnRootLayoutFirstLoaded;
        _ = Motion.FadeInAsync(RootLayoutGrid, 300);
    }

    /// <summary>给侧边栏导航项挂上悬停微动效与背景渐变。</summary>
    private void EnableNavItemMotion()
    {
        foreach (var item in RootNavigationView.MenuItems.OfType<NavigationViewItem>())
        {
            AttachNavItemMotion(item);
        }

        foreach (var item in RootNavigationView.FooterMenuItems.OfType<NavigationViewItem>())
        {
            AttachNavItemMotion(item);
        }
    }

    private static void AttachNavItemMotion(NavigationViewItem item)
    {
        // 悬停时图标右移 2px，移出复位。
        item.PointerEntered += (_, _) => Motion.ShiftX(item.Icon as FrameworkElement, 2);
        item.PointerExited += (_, _) => Motion.ShiftX(item.Icon as FrameworkElement, 0);
        item.PointerCanceled += (_, _) => Motion.ShiftX(item.Icon as FrameworkElement, 0);

        // 模板里的 ContentGrid 负责绘制悬停/选中背景，补一层 140ms 的背景过渡，
        // 让背景色渐变而不是瞬间跳变。
        item.Loaded += (_, _) =>
        {
            if (!Motion.AnimationsEnabled)
            {
                return;
            }

            if (FindDescendant(item, "ContentGrid") is Panel panel && panel.BackgroundTransition is null)
            {
                panel.BackgroundTransition = new BrushTransition
                {
                    Duration = TimeSpan.FromMilliseconds(140)
                };
            }
        };
    }

    private static FrameworkElement? FindDescendant(DependencyObject root, string name)
    {
        var count = VisualTreeHelper.GetChildrenCount(root);
        for (var i = 0; i < count; i++)
        {
            var child = VisualTreeHelper.GetChild(root, i);
            if (child is FrameworkElement element && element.Name == name)
            {
                return element;
            }

            if (FindDescendant(child, name) is { } found)
            {
                return found;
            }
        }

        return null;
    }

    /// <summary>点击系统通知：把窗口带到前台并打开通知对应的聊天房间（argument 形如 room=group / room=pm:1:2）。</summary>
    private void OnNotificationInvoked(string argument)
    {
        // 下载完成的通知带 openpath=<目录>：点开后直接定位到下载好的文件所在文件夹。
        if (TryHandleOpenPath(argument))
        {
            return;
        }

        var room = ParseRoomArgument(argument);
        if (string.IsNullOrEmpty(room))
        {
            return;
        }

        // 灵动岛淡出期间还能再点一次，重复事件会让导航重入；直接丢弃。
        if (Interlocked.Exchange(ref _notificationClickBusy, 1) == 1)
        {
            return;
        }

        // 不在通知回调里同步做「窗口激活 + 页面导航」：排到下一轮 UI 队列，
        // 避免和通知通道、WebView2/页面初始化互相卡住。
        var queued = DispatcherQueue.TryEnqueue(DispatcherQueuePriority.Normal, async () =>
        {
            try
            {
                AppLog.Info($"收到灵动岛点击：room={room}，当前页={ContentFrame.CurrentSourcePageType?.Name ?? "无"}");

                // 最小化时 AppWindow.Show() 不会还原窗口（只能处理「已隐藏到托盘」），
                // 必须先 Restore()，否则窗口一直最小化、看起来像卡死。
                if (AppWindow.Presenter is OverlappedPresenter { State: OverlappedPresenterState.Minimized } presenter)
                {
                    presenter.Restore();
                    AppLog.Info("通知点击：窗口已从最小化还原。");
                }

                AppWindow.Show();
                TrayIconService.Hide(s_hwnd);
                Activate();
                SetForegroundWindow(s_hwnd);
                AppLog.Info("通知点击：窗口已显示并激活。");

                // 让窗口激活先落地，再创建聊天页（页面 XAML 较重），避免同一轮消息循环里
                // 激活 + 建页互相卡住。
                await Task.Delay(30);

                // 是否用原生/网页聊天室，完全交给 ChatPage 按「设置 → 聊天室运行模式」和
                // 周一/周三 07:00–09:40 的定时规则判断，这里不再强制。
                if (ContentFrame.CurrentSourcePageType != typeof(ChatPage))
                {
                    ChatHub.PendingRoom = room;
                    RootNavigationView.SelectedItem = ChatNavItem;
                    AppLog.Info("通知点击：开始导航到聊天室页。");
                }
                else
                {
                    RootNavigationView.SelectedItem = ChatNavItem;
                    ChatHub.RequestOpenRoom(room!);
                    AppLog.Info("通知点击：聊天室页已打开，直接切房。");
                }
            }
            catch (Exception ex)
            {
                AppLog.Warn($"处理通知点击失败：{ex.Message}");
            }
            finally
            {
                Interlocked.Exchange(ref _notificationClickBusy, 0);
            }
        });

        if (!queued)
        {
            Interlocked.Exchange(ref _notificationClickBusy, 0);
        }
    }

    /// <summary>处理「打开下载目录」类通知参数。</summary>
    private static bool TryHandleOpenPath(string argument)
    {
        const string prefix = "openpath=";
        if (!argument.StartsWith(prefix, StringComparison.OrdinalIgnoreCase))
        {
            return false;
        }

        var path = Uri.UnescapeDataString(argument[prefix.Length..]);
        if (string.IsNullOrWhiteSpace(path) || !Directory.Exists(path))
        {
            AppLog.Warn($"通知指定的目录不存在：{path}");
            return true;    // 参数已经消费掉，不要再当房间参数解析
        }

        try
        {
            Process.Start(new ProcessStartInfo("explorer.exe", $"\"{path}\"") { UseShellExecute = true });
        }
        catch (Exception ex)
        {
            AppLog.Warn($"打开目录失败：{ex.Message}");
        }

        return true;
    }

    /// <summary>从通知参数里取出 room 值；参数是 key=value&... 形式，值做过 URL 编码。</summary>
    private static string? ParseRoomArgument(string argument)
    {
        if (string.IsNullOrWhiteSpace(argument))
        {
            return null;
        }
        foreach (var pair in argument.Split('&', StringSplitOptions.RemoveEmptyEntries))
        {
            var idx = pair.IndexOf('=');
            var key = idx < 0 ? pair : pair[..idx];
            if (key != "room")
            {
                continue;
            }
            var value = idx < 0 ? string.Empty : pair[(idx + 1)..];
            return Uri.UnescapeDataString(value);
        }
        return null;
    }

    private void OnBusyChanged(bool isBusy)
    {
        BusyRing.IsActive = isBusy;
        BusyRing.Visibility = isBusy ? Visibility.Visible : Visibility.Collapsed;
    }

    /// <summary>把主题套用到内容根（无打包下 Application.RequestedTheme 不可后置，故走根元素 RequestedTheme）。</summary>
    public void ApplyTheme(ElementTheme theme)
    {
        if (Content is FrameworkElement root)
        {
            root.RequestedTheme = theme;
        }
    }

    /// <summary>自定义背景视频的播放器（静音循环）。</summary>
    private readonly MediaPlayer? _backgroundPlayer;

    /// <summary>视频类背景扩展名（与设置页文件选择器、SettingsService 白名单保持一致）。</summary>
    private static readonly string[] CustomBackgroundVideoExtensions =
        [".mp4", ".m4v", ".mov", ".wmv", ".avi", ".mkv"];

    /// <summary>让背景图的布局尺寸始终跟随窗口客户区，GIF 和大图也能实时缩放。</summary>
    private void RootLayoutGrid_SizeChanged(object sender, SizeChangedEventArgs e)
    {
        if (e.NewSize.Width <= 0 || e.NewSize.Height <= 0)
        {
            return;
        }

        CustomBackgroundImage.Width = e.NewSize.Width;
        CustomBackgroundImage.Height = e.NewSize.Height;
    }

    /// <summary>按当前设置加载自定义背景。</summary>
    internal void ApplyCustomBackground(AppSettings settings)
    {
        ApplyCustomBackground(
            AppState.SettingsService.GetCustomBackgroundImagePath(settings),
            settings.CustomBackgroundEnabled,
            settings.CustomBackgroundOpacity);
    }

    /// <summary>应用或隐藏自定义背景：图片走 Image（保留 GIF 动画），视频走 MediaPlayerElement（静音循环）。</summary>
    internal void ApplyCustomBackground(string? path, bool enabled, double opacity)
    {
        // 两层先都收起来：图片与视频互斥，切换后不能叠在一起。
        HideBackgroundImage();
        StopBackgroundVideo();

        if (!enabled || string.IsNullOrWhiteSpace(path) || !File.Exists(path))
        {
            return;
        }

        var clamped = Math.Clamp(opacity, 0.1, 0.9);
        if (CustomBackgroundVideoExtensions.Contains(Path.GetExtension(path), StringComparer.OrdinalIgnoreCase))
        {
            PlayBackgroundVideo(path, clamped);
            return;
        }

        try
        {
            CustomBackgroundImage.Source = new BitmapImage
            {
                UriSource = new Uri(Path.GetFullPath(path), UriKind.Absolute),
                CreateOptions = BitmapCreateOptions.IgnoreImageCache
            };
            CustomBackgroundImage.Opacity = clamped;
            CustomBackgroundImage.Visibility = Visibility.Visible;
        }
        catch (Exception ex)
        {
            HideBackgroundImage();
            AppLog.Warn($"加载自定义背景失败：{ex.Message}");
        }
    }

    private void PlayBackgroundVideo(string path, double opacity)
    {
        try
        {
            var player = _backgroundPlayer
                ?? throw new InvalidOperationException("背景视频的播放器未初始化。");

            player.Source = MediaSource.CreateFromUri(new Uri(Path.GetFullPath(path), UriKind.Absolute));
            CustomBackgroundMedia.Opacity = opacity;
            CustomBackgroundMedia.Visibility = Visibility.Visible;
            player.Play();
        }
        catch (Exception ex)
        {
            StopBackgroundVideo();
            AppLog.Warn($"加载自定义背景视频失败：{ex.Message}");
        }
    }

    private void StopBackgroundVideo()
    {
        try
        {
            if (_backgroundPlayer is { } player)
            {
                player.Pause();
                player.Source = null;   // 释放文件句柄，否则换背景/删文件会被占用
            }
        }
        catch (Exception ex)
        {
            AppLog.Warn($"停止背景视频失败：{ex.Message}");
        }

        CustomBackgroundMedia.Opacity = 0;
        CustomBackgroundMedia.Visibility = Visibility.Collapsed;
    }

    private void HideBackgroundImage()
    {
        CustomBackgroundImage.Source = null;
        CustomBackgroundImage.Opacity = 0;
        CustomBackgroundImage.Visibility = Visibility.Collapsed;
    }

    /// <summary>本地化导航项文字；语言切换时由 Loc.LanguageChanged 再次调用。</summary>
    private void RefreshNavText()
    {
        LoginNavItem.Content = Loc.T("Nav_Login");
        CloudGameNavItem.Content = Loc.T("Nav_CloudGame");
        ChatNavItem.Content = Loc.T("Nav_Chat");
        GroupFilesNavItem.Content = Loc.T("Nav_GroupFiles");
        LibraryNavItem.Content = Loc.T("Nav_Library");
        CachedAccountsNavItem.Content = Loc.T("Nav_CachedAccounts");
        ToolboxNavItem.Content = Loc.T("Nav_Toolbox");
        CloudSaveNavItem.Content = Loc.T("Nav_CloudSave");
        LanTransferNavItem.Content = Loc.T("Nav_LanTransfer");
        if (!AppEdition.IsNoJiYu)
        {
            ToolsNavItem.Content = Loc.T("Nav_Tools");
        }
        SettingsNavItem.Content = Loc.T("Nav_Settings");
        AboutNavItem.Content = Loc.T("Nav_About");

        // 气泡的悬停提示也是本地化文案。
        if (TipBubbleHost is not null)
        {
            ToolTipService.SetToolTip(TipBubbleHost, Loc.T("Tip_Tap_Hint"));
        }
    }

    // ---------------- 导航栏 tips 气泡 ----------------

    private DispatcherQueueTimer? _tipTimer;

    /// <summary>首次立即取一条，之后每 60 秒自动换一条。</summary>
    private void StartTipBubble()
    {
        UpdateTipBubbleVisibility();
        _ = RefreshTipAsync();

        _tipTimer = DispatcherQueue.CreateTimer();
        _tipTimer.Interval = TimeSpan.FromSeconds(60);
        _tipTimer.Tick += (_, _) => _ = RefreshTipAsync();
        _tipTimer.Start();
    }

    /// <summary>取一条新文案；失败时 TipService 自己回退本地短句，这里只兜住异常。</summary>
    private async Task RefreshTipAsync()
    {
        if (TipTextBlock is null)
        {
            return;
        }

        try
        {
            var text = await TipService.FetchAsync();
            if (TipTextBlock is not null && !string.IsNullOrWhiteSpace(text))
            {
                TipTextBlock.Text = text;
            }
        }
        catch (Exception ex)
        {
            AppLog.Debug($"刷新 tips 失败：{ex.Message}");
        }
    }

    private void TipBubble_Tapped(object sender, TappedRoutedEventArgs e)
    {
        e.Handled = true;
        _ = RefreshTipAsync();

        // 手动换过之后重新计时，避免刚点完一秒又自动跳走。
        _tipTimer?.Stop();
        _tipTimer?.Start();
    }

    private void UpdateTipBubbleVisibility()
    {
        if (TipBubbleHost is null)
        {
            return;
        }

        // 折叠状态下导航栏只有 48px 宽，气泡会被压成一条竖线，直接藏起来。
        TipBubbleHost.Visibility = RootNavigationView.IsPaneOpen ? Visibility.Visible : Visibility.Collapsed;
    }

    private void RootNavigationView_PaneOpened(NavigationView sender, object args) => UpdateTipBubbleVisibility();

    private void RootNavigationView_PaneClosed(NavigationView sender, object args) => UpdateTipBubbleVisibility();

    private void SetWindowIcon()
    {
        var iconPath = Path.Combine(AppContext.BaseDirectory, "Assets", "AppIcon.ico");
        if (File.Exists(iconPath))
        {
            AppWindow.SetIcon(iconPath);
        }
    }

    private unsafe void ConfigureWindowSize()
    {
        s_hwnd = WinRT.Interop.WindowNative.GetWindowHandle(this);
        var scale = GetDpiForWindow(s_hwnd) / 96.0;

        AppWindow.Resize(new SizeInt32(
            (int)Math.Ceiling(InitialWindowWidth * scale),
            (int)Math.Ceiling(InitialWindowHeight * scale)));

        // 用 WM_GETMINMAXINFO 子类化实时按当前 DPI 计算最小尺寸，
        // 跨多显示器 / DPI 变化时 OverlappedPresenter.PreferredMinimum*（启动时固定的物理像素）会失效。
        SetWindowSubclass(s_hwnd, &SubclassProc, WindowSubclassId, 0);
        Closed += OnClosed;
    }

    private unsafe void OnClosed(object sender, WindowEventArgs args)
    {
        RemoveWindowSubclass(s_hwnd, &SubclassProc, WindowSubclassId);
    }

    [UnmanagedCallersOnly(CallConvs = [typeof(CallConvStdcall)])]
    private static unsafe nint SubclassProc(
        nint hWnd,
        uint message,
        nint wParam,
        nint lParam,
        nuint subclassId,
        nuint referenceData)
    {
        if (message == TrayIconService.WmTrayIcon)
        {
            try
            {
                if (TrayIconService.HandleCallback(hWnd, lParam, out var restore) && restore)
                {
                    Instance?.RestoreFromTray();
                }
            }
            catch (Exception ex)
            {
                AppLog.Warn($"处理托盘消息失败：{ex.Message}");
            }

            return 0;
        }

        if (message == TrayIconService.WmTrayCommand)
        {
            var command = (int)wParam;
            if (command == TrayIconService.CommandShow)
            {
                Instance?.RestoreFromTray();
            }
            else if (command == TrayIconService.CommandExit)
            {
                Instance?.ExitFromTray();
            }

            return 0;
        }

        if (message == WmHotkey)
        {
            var hotkeyId = (int)wParam;

            if (hotkeyId == ScreenshotService.HotkeyId)
            {
                // UnmanagedCallersOnly 里不能让异常跨边界，兜底住。
                try
                {
                    ScreenshotService.BeginCapture();
                }
                catch (Exception ex)
                {
                    AppLog.Warn($"截图触发失败：{ex.Message}");
                }

                return 0;
            }

            if (hotkeyId == JiYuService.BossHotkeyId)
            {
                try
                {
                    // 老板键：把当前广播窗口拉成全屏并激活；按设置可连茶π窗口一起藏到托盘。
                    PerformBossKey();
                }
                catch (Exception ex)
                {
                    AppLog.Warn($"老板键触发失败：{ex.Message}");
                }

                return 0;
            }

            if (hotkeyId == JiYuService.FullscreenHotkeyId)
            {
                try
                {
                    // 转发给原版助手执行伪装全屏（原版默认 Ctrl+Alt+F，这里用客户端注册的键位）。
                    JiYuService.TriggerFakeFullscreen();
                }
                catch (Exception ex)
                {
                    AppLog.Warn($"伪装全屏热键触发失败：{ex.Message}");
                }

                return 0;
            }
        }

        if (message == WmGetMinMaxInfo)
        {
            var scale = GetDpiForWindow(hWnd) / 96.0;
            var info = (MinMaxInfo*)lParam;
            info->MinTrackSize.X = (int)Math.Ceiling(MinWindowWidth * scale);
            info->MinTrackSize.Y = (int)Math.Ceiling(MinWindowHeight * scale);
            return 0;
        }

        return DefSubclassProc(hWnd, message, wParam, lParam);
    }

    [LibraryImport("user32.dll")]
    private static partial uint GetDpiForWindow(nint hwnd);

    [LibraryImport("user32.dll")]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static partial bool SetForegroundWindow(nint hWnd);

    [LibraryImport("comctl32.dll", SetLastError = true)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static unsafe partial bool SetWindowSubclass(
        nint hWnd,
        delegate* unmanaged[Stdcall]<nint, uint, nint, nint, nuint, nuint, nint> callback,
        nuint subclassId,
        nuint referenceData);

    [LibraryImport("comctl32.dll", SetLastError = true)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static unsafe partial bool RemoveWindowSubclass(
        nint hWnd,
        delegate* unmanaged[Stdcall]<nint, uint, nint, nint, nuint, nuint, nint> callback,
        nuint subclassId);

    [LibraryImport("comctl32.dll")]
    private static partial nint DefSubclassProc(nint hWnd, uint message, nint wParam, nint lParam);

    [StructLayout(LayoutKind.Sequential)]
    private struct Point
    {
        public int X;
        public int Y;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct MinMaxInfo
    {
        public Point Reserved;
        public Point MaxSize;
        public Point MaxPosition;
        public Point MinTrackSize;
        public Point MaxTrackSize;
    }
}
