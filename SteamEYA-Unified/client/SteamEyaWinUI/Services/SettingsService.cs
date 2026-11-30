using System.IO;
using System.Text.Json;
using System.Text.Json.Serialization;
using SteamEyaWinUI.Models;

namespace SteamEyaWinUI.Services;

/// <summary>
/// 应用级设置（语言、主题）的持久化。存于 %AppData%\SteamEYA\settings.json，与账号历史同目录。
/// 读写以同步小文件为主，调用方不多（启动读一次、设置页改动时写），故用简单锁而非账号历史那套文件门。
/// </summary>
internal sealed class SettingsService
{
    private const string AppFolderName = "SteamEYA";
    private const string SettingsFileName = "settings.json";

    private readonly string _settingsFilePath;
    private readonly object _gate = new();

    public SettingsService()
    {
        var appData = Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData);
        AppFolderPath = Path.Combine(appData, AppFolderName);
        _settingsFilePath = Path.Combine(AppFolderPath, SettingsFileName);
    }

    /// <summary>数据根目录（%AppData%\SteamEYA），供“打开数据目录”使用。</summary>
    public string AppFolderPath { get; }

    public AppSettings Load()
    {
        lock (_gate)
        {
            try
            {
                if (File.Exists(_settingsFilePath))
                {
                    var json = File.ReadAllText(_settingsFilePath);
                    var settings = JsonSerializer.Deserialize(json, AppSettingsJsonContext.Default.AppSettings);
                    if (settings is not null)
                    {
                        return settings;
                    }
                }
            }
            catch (Exception ex)
            {
                AppLog.Error("读取应用设置失败，按默认设置处理。", ex);
            }

            return new AppSettings();
        }
    }

    // 自定义背景可选类型：图片（含 GIF）+ 视频（由主窗口用 MediaPlayerElement 静音循环播放）。
    private static readonly HashSet<string> AllowedCustomBackgroundExtensions =
        new(StringComparer.OrdinalIgnoreCase)
        {
            ".png", ".jpg", ".jpeg", ".gif", ".bmp",
            ".mp4", ".m4v", ".mov", ".wmv", ".avi", ".mkv"
        };

    /// <summary>解析可用的自定义背景路径；未设置、文件缺失或设置被篡改时返回 null。</summary>
    public string? GetCustomBackgroundImagePath(AppSettings settings)
    {
        var storedName = settings.CustomBackgroundImageFileName;
        if (string.IsNullOrWhiteSpace(storedName))
        {
            return null;
        }

        var fileName = Path.GetFileName(storedName);
        if (!string.Equals(fileName, storedName, StringComparison.Ordinal) ||
            !AllowedCustomBackgroundExtensions.Contains(Path.GetExtension(fileName)))
        {
            return null;
        }

        var path = Path.Combine(AppFolderPath, "personalization", fileName);
        return File.Exists(path) ? path : null;
    }

    /// <summary>把选择器返回的背景文件复制到数据目录，返回持久化的唯一文件名。</summary>
    public string ImportCustomBackgroundImage(string sourcePath)
    {
        if (string.IsNullOrWhiteSpace(sourcePath) || !File.Exists(sourcePath))
        {
            throw new FileNotFoundException("The selected background file does not exist.", sourcePath);
        }

        var extension = Path.GetExtension(sourcePath).ToLowerInvariant();
        if (!AllowedCustomBackgroundExtensions.Contains(extension))
        {
            throw new InvalidDataException($"Unsupported background file type: {extension}");
        }

        var folder = Path.Combine(AppFolderPath, "personalization");
        Directory.CreateDirectory(folder);
        var fileName = "custom-background-" + Guid.NewGuid().ToString("N") + extension;
        var destinationPath = Path.Combine(folder, fileName);
        var tempPath = destinationPath + "." + Path.GetRandomFileName() + ".tmp";

        try
        {
            File.Copy(sourcePath, tempPath, overwrite: true);
            File.Move(tempPath, destinationPath, overwrite: true);
        }
        finally
        {
            try
            {
                File.Delete(tempPath);
            }
            catch
            {
                // 清理临时文件失败不影响已复制背景的可用性。
            }
        }

        return fileName;
    }

    /// <summary>删除除当前背景外的旧文件；文件被媒体解码器占用时留待下次清理。</summary>
    public void DeleteOtherCustomBackgroundImages(string? keepFileName)
    {
        var folder = Path.Combine(AppFolderPath, "personalization");
        if (!Directory.Exists(folder))
        {
            return;
        }

        foreach (var path in Directory.EnumerateFiles(folder, "custom-background-*"))
        {
            if (!string.IsNullOrWhiteSpace(keepFileName) &&
                string.Equals(Path.GetFileName(path), Path.GetFileName(keepFileName), StringComparison.OrdinalIgnoreCase))
            {
                continue;
            }

            TryDeleteBackgroundFile(path);
        }
    }

    /// <summary>删除所有已保存的自定义背景文件。</summary>
    public void DeleteCustomBackgroundImages()
    {
        var folder = Path.Combine(AppFolderPath, "personalization");
        if (!Directory.Exists(folder))
        {
            return;
        }

        foreach (var path in Directory.EnumerateFiles(folder, "custom-background-*"))
        {
            TryDeleteBackgroundFile(path);
        }
    }

    private static void TryDeleteBackgroundFile(string path)
    {
        try
        {
            File.Delete(path);
        }
        catch (Exception ex)
        {
            AppLog.Warn($"删除自定义背景失败：{ex.Message}");
        }
    }

    public void Save(AppSettings settings)
    {
        lock (_gate)
        {
            // 先写临时文件再原子替换，避免写入中断留下半截 settings.json。
            var tempPath = _settingsFilePath + "." + Path.GetRandomFileName() + ".tmp";
            try
            {
                Directory.CreateDirectory(AppFolderPath);
                var json = JsonSerializer.Serialize(settings, AppSettingsJsonContext.Default.AppSettings);

                File.WriteAllText(tempPath, json);
                if (File.Exists(_settingsFilePath))
                {
                    File.Replace(tempPath, _settingsFilePath, null, ignoreMetadataErrors: true);
                }
                else
                {
                    File.Move(tempPath, _settingsFilePath);
                }
            }
            catch (Exception ex)
            {
                AppLog.Error("保存应用设置失败。", ex);
                try
                {
                    File.Delete(tempPath);
                }
                catch
                {
                    // 清理残留临时文件失败无需上报。
                }
            }
        }
    }
}

internal sealed class AppSettings
{
    /// <summary>界面语言代码：zh-Hans / en / zh-Hant。null 表示尚未选择（首次启动按系统语言推断）。</summary>
    public string? Language { get; set; }

    /// <summary>这份设置当前归属的账号（登录名）；用于换账号时判断是否需要从服务端覆盖。</summary>
    public string? SettingsOwnerUsername { get; set; }

    /// <summary>个性化设置最后一次本地修改时间（Unix 毫秒），与云端 updatedAt 比较决定拉取还是推送。</summary>
    public long SettingsUpdatedAt { get; set; }

    /// <summary>主题：Default（跟随系统）/ Light / Dark。</summary>
    public string Theme { get; set; } = "Default";

    /// <summary>
    /// 已解析并持久化的 Steam 安装目录（含 steam.exe 的根目录）。首次启动自动检测后写入，之后直接复用，
    /// 不必每次上号重新检测。null/空表示尚未解析；失效（目录里找不到 steam.exe）时会重新自动检测，
    /// 仍找不到则弹框让用户手动选择。详见 <see cref="SteamPathCoordinator"/>。
    /// </summary>
    public string? SteamInstallPath { get; set; }

    /// <summary>
    /// 百宝箱·多线程下载的默认保存目录。null/空表示用安装目录下的 Downloads。
    /// </summary>
    public string? DownloadDirectory { get; set; }

    /// <summary>百宝箱·多线程下载的默认线程数（分片并发上限），范围 1–256，默认 64。</summary>
    public int DownloadThreadCount { get; set; } = DefaultDownloadThreadCount;

    /// <summary>同时进行的下载任务数，默认 1（避免多个任务同时各开 64 连接）。</summary>
    public int DownloadConcurrentTasks { get; set; } = 1;

    /// <summary>
    /// GitHub 加速源前缀列表（按用户排序，检查更新与下载更新都按此顺序取第一个可用）。
    /// null 或空表示使用内置默认列表（gh.dayiu.cn 等）。
    /// </summary>
    public List<string>? UpdateMirrors { get; set; }

    public const int DefaultDownloadThreadCount = 64;

    /// <summary>自定义界面主题色，格式 #RRGGBB 或 #AARRGGBB；null 表示使用默认 Aurora 主题色。</summary>
    public string? UiColor { get; set; }

    /// <summary>是否每秒自动旋转界面主题色。</summary>
    public bool UiColorAnimated { get; set; }

    /// <summary>液体玻璃总开关：关闭后卡片回到普通半透明样式（默认开启）。</summary>
    public bool GlassEnabled { get; set; } = true;

    /// <summary>玻璃效果开关：关闭后保留半透明卡片但不再做模糊/折射，适合低配或远程桌面。</summary>
    public bool GlassEffectEnabled { get; set; } = true;

    /// <summary>玻璃材质：Liquid（液体玻璃，带折射与色散）/ Frosted（磨砂玻璃，只模糊不形变）。</summary>
    public string GlassMaterial { get; set; } = "Liquid";

    public const double DefaultGlassBlurRadius = 12;
    public const double DefaultGlassRefractionStrength = 24;
    public const double DefaultGlassDispersionStrength = 1.2;
    public const double DefaultGlassTintOpacity = 0.08;

    /// <summary>玻璃模糊半径（DIP），范围 0–64。</summary>
    public double GlassBlurRadius { get; set; } = DefaultGlassBlurRadius;

    /// <summary>液体玻璃折射强度，范围 0–128；磨砂材质下忽略。</summary>
    public double GlassRefractionStrength { get; set; } = DefaultGlassRefractionStrength;

    /// <summary>液体玻璃色散强度，范围 0–16；磨砂材质下忽略。</summary>
    public double GlassDispersionStrength { get; set; } = DefaultGlassDispersionStrength;

    /// <summary>玻璃色调不透明度，范围 0–1。</summary>
    public double GlassTintOpacity { get; set; } = DefaultGlassTintOpacity;

    /// <summary>
    /// 聊天室运行模式：Auto（自动：优先完整版，加载失败回退原生）/ Web（完整版，内嵌网页版）/ Native（原生版）。
    /// 系统内嵌网页版（WebView2）不可用时，可在设置里强制改用原生版，避免初始化卡死。
    /// </summary>
    public string ChatMode { get; set; } = "Auto";

    /// <summary>
    /// 在线/离线运行模式偏好：Auto（默认，自动双向切换）/ Online（优先在线，断网降级、恢复回在线）/ Offline（始终离线）。
    /// 实际运行态由 <see cref="NetworkModeService"/> 统一维护。
    /// </summary>
    public string NetworkMode { get; set; } = "Auto";

    /// <summary>
    /// 局域网防火墙入站规则（TCP 8898 / UDP 8899）是否已成功添加。成功一次后不再弹 UAC，
    /// 规则被清掉时可在「局域网互传」页手动重新放行。
    /// </summary>
    public bool LanFirewallReady { get; set; }

    /// <summary>自定义背景默认不透明度。</summary>
    public const double DefaultCustomBackgroundOpacity = 0.4;

    /// <summary>是否启用用户自定义图片/视频背景。</summary>
    public bool CustomBackgroundEnabled { get; set; }

    /// <summary>数据目录 personalization 文件夹内的自定义背景文件名；null 表示尚未设置。</summary>
    public string? CustomBackgroundImageFileName { get; set; }

    /// <summary>自定义背景不透明度，范围 0.1～0.9。</summary>
    public double CustomBackgroundOpacity { get; set; } = DefaultCustomBackgroundOpacity;

    /// <summary>点右上角关闭时的行为："tray"（隐藏到托盘，默认）或 "exit"（直接退出）。</summary>
    public string CloseAction { get; set; } = "tray";

    /// <summary>是否记住关闭选择、不再每次询问。</summary>
    public bool RememberCloseAction { get; set; }

    /// <summary>
    /// 通知发送方式："system"（默认，系统通知；通道不可用时自动退回浮窗）、
    /// "auto"（系统优先，不可用时浮窗）、"inapp"（只弹应用内浮窗）、"off"（关闭）。
    /// </summary>
    public string NotificationMode { get; set; } = "system";

    /// <summary>灵动岛通知自动收起时长（秒），默认 3 秒；设置页可调。</summary>
    public int IslandDurationSeconds { get; set; } = 3;

    /// <summary>聊天室新消息是否弹系统通知（个人中心可关闭；与全局 <see cref="NotificationMode"/> 叠加生效）。</summary>
    public bool ChatNotifyEnabled { get; set; } = true;

    /// <summary>聊天通知内容：detail（发送人 + 消息内容，默认）/ summary（你有 N 条新消息）。</summary>
    public string ChatNotifyMode { get; set; } = "detail";

    /// <summary>调试模式：开启后额外写入 DEBUG 级别过程日志（通知/下载/聊天链路）。</summary>
    public bool DebugMode { get; set; }

    /// <summary>截图全局热键的修饰键（Win32 MOD_* 位组合），默认 Alt。</summary>
    public uint ScreenshotHotkeyMods { get; set; } = 0x0001;

    /// <summary>截图全局热键的虚拟键码，默认 A。</summary>
    public uint ScreenshotHotkeyVk { get; set; } = 0x41;

    /// <summary>「小工具」页：是否启用极域注入（开启后客户端启动时拉起内置原版 JiYuTrainer 并注入）。</summary>
    public bool JiYuEnabled { get; set; } = true;

    /// <summary>「小工具」页：退出客户端时是否一并结束本次启动的内置极域助手。</summary>
    public bool JiYuCloseWithApp { get; set; } = true;

    /// <summary>「小工具」页：是否启用老板键（把广播窗口恢复成全屏）。</summary>
    public bool JiYuBossKeyEnabled { get; set; } = true;

    /// <summary>老板键修饰键（Win32 MOD_* 位组合，Ctrl=2 / Alt=1 / Shift=4 / Win=8），默认 Ctrl+Alt。</summary>
    public uint JiYuBossKeyMods { get; set; } = ScreenshotService.ModControl | ScreenshotService.ModAlt;

    /// <summary>老板键虚拟键码，默认 B。</summary>
    public uint JiYuBossKeyVk { get; set; } = 0x42;

    /// <summary>老板键触发时是否把茶π窗口一起隐藏到托盘。</summary>
    public bool JiYuBossKeyHideWindows { get; set; }

    /// <summary>「小工具」页：是否启用 Ctrl+Shift+F 伪装全屏热键（转发给内置助手执行）。</summary>
    public bool JiYuFullscreenHotkeyEnabled { get; set; } = true;

    /// <summary>伪装全屏热键修饰键，默认 Ctrl+Shift。</summary>
    public uint JiYuFullscreenHotkeyMods { get; set; } = ScreenshotService.ModControl | ScreenshotService.ModShift;

    /// <summary>伪装全屏热键虚拟键码，默认 F。</summary>
    public uint JiYuFullscreenHotkeyVk { get; set; } = 0x46;
}

// 与账号历史一致用 source generator：JsonSerializerDefaults.Web（camelCase、大小写不敏感），AOT 下可读写。
[JsonSourceGenerationOptions(JsonSerializerDefaults.Web, WriteIndented = true)]
[JsonSerializable(typeof(AppSettings))]
internal sealed partial class AppSettingsJsonContext : JsonSerializerContext;
