using System.Text.Json;
using System.Text.Json.Serialization;
using QuickAnswer.Core.Models;

namespace QuickAnswer.Core.Storage;

/// <summary>识别方式。</summary>
public enum WorkMode
{
    /// <summary>截图 → OCR → 题库/AI。省流量、能命中题库，但受 OCR 准确率拖累。</summary>
    Ocr = 0,

    /// <summary>截图直接交给多模态模型。排版再乱也能读，代价是每次都走模型、更慢。</summary>
    Vision = 1,
}

/// <summary>
/// 本地配置。存放于 %LOCALAPPDATA%\QuickAnswer\config.json。
///
/// 说明：登录 token 是明文存的。这里权衡过 —— DPAPI 能加一层，但要额外引一个包、
/// 且在同一用户下运行的任何程序都能解开，实际防护收益很低。真正的防线是服务端
/// JWT 的 7 天有效期。如果后续要发给别人用，再补 DPAPI。
/// </summary>
public sealed class AppConfig
{
    private static readonly JsonSerializerOptions Opts = new()
    {
        WriteIndented = true,
        DefaultIgnoreCondition = JsonIgnoreCondition.WhenWritingNull,
    };

    // ---- 服务器与账号 ----
    /// <summary>内置服务器地址。老版本配置里的 127.0.0.1 会在加载时自动迁移到这个地址。</summary>
    public const string DefaultServerUrl = "https://chat.teatt.top";

    public string ServerUrl { get; set; } = DefaultServerUrl;
    public string? Token { get; set; }
    public string? Username { get; set; }
    public string? Nickname { get; set; }
    public string? ModelId { get; set; }

    // ---- 识别 ----
    public ScreenRect? Region { get; set; }

    /// <summary>工作模式：走 OCR，还是把截图直接喂给多模态模型。</summary>
    public WorkMode Mode { get; set; } = WorkMode.Ocr;

    /// <summary>检测间隔（毫秒）。200–5000。</summary>
    public int IntervalMs { get; set; } = 1000;

    /// <summary>
    /// 同一题判定：新指纹与上一题的相似度高于此值就认为没换题，不再请求接口。
    /// 曾经是 0.70，等于「题干像就跳过」，模板题全被吃掉，所以提到 0.95。
    /// </summary>
    public double ChangeThreshold { get; set; } = 0.95;

    /// <summary>
    /// 题库命中阈值：低于此值改问 AI，宁慢不给错。
    /// 服务端已经做了选项映射校验，这里不需要卡到 0.85 那么死。
    /// </summary>
    public double HitThreshold { get; set; } = 0.78;

    /// <summary>OCR 前的放大倍数。小字识别率靠它，不要低于 1.5。实际会用自适应倍数覆盖。</summary>
    public double OcrScale { get; set; } = 2.0;

    /// <summary>
    /// OCR 认出来的文本像题目、但置信度/质量分过低时，自动改用 AI 识图兜底一次，
    /// 而不是直接把"看不清"丢给用户。
    /// </summary>
    public bool AutoVisionFallback { get; set; } = true;

    /// <summary>保留最近 20 次识别样本（截图 + 文本）到 %LOCALAPPDATA%\QuickAnswer\diag，用于排查识别问题。</summary>
    public bool SaveDiagnostics { get; set; } = true;

    // ---- 呈现 ----
    /// <summary>true = 隐蔽模式（在题目上直接标注）；false = 悬浮窗。</summary>
    public bool StealthMode { get; set; }

    // ---- 悬浮小窗外观 ----
    /// <summary>答案字母字号（逻辑像素），20–120。</summary>
    public double OverlayFontSize { get; set; } = 54;

    /// <summary>小窗文字颜色，#RRGGBB。</summary>
    public string OverlayFontColor { get; set; } = "#FFFFFF";

    /// <summary>小窗文字不透明度 0.1–1.0（背景透明度是 OverlayOpacity）。</summary>
    public double OverlayTextOpacity { get; set; } = 1.0;

    /// <summary>小窗整体缩放 0.7–1.6，同时改变窗口尺寸。</summary>
    public double OverlayScale { get; set; } = 1.0;

    public double OverlayOpacity { get; set; } = 0.30;

    public bool ClickThrough { get; set; } = true;

    /// <summary>隐蔽模式浮层的记忆位置（物理像素）。-1 = 屏幕中央。</summary>
    public int StealthLeft { get; set; } = -1;
    public int StealthTop { get; set; } = -1;

    /// <summary>隐蔽模式浮层点击穿透。开着就不能拖动（只能从设置页复位位置）。</summary>
    public bool StealthClickThrough { get; set; }

    /// <summary>
    /// 填空题 / 简答题出答案后自动放进剪贴板。
    /// 判断、单选、多选不触发 —— 一个字母复制过去没意义，还会毁掉用户自己复制的东西。
    /// </summary>
    public bool AutoCopyAnswer { get; set; } = true;

    /// <summary>窗口从屏幕捕获中排除。关掉它才能被 OBS/极域录到。</summary>
    public bool ProtectFromCapture { get; set; } = true;

    public int OverlayLeft { get; set; } = -1;   // -1 = 用默认右下角
    public int OverlayTop { get; set; } = -1;

    // ---- 运行状态（不参与界面展示，但值得记住）----
    public bool AutoLoop { get; set; }
    public int TodayCount { get; set; }
    public int TodayHit { get; set; }
    public string TodayDate { get; set; } = "";

    // ---------------------------------------------------------------- 读写

    public static string Dir =>
        Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "QuickAnswer");

    public static string FilePath => Path.Combine(Dir, "config.json");

    public static AppConfig Load()
    {
        try
        {
            if (File.Exists(FilePath))
            {
                var json = File.ReadAllText(FilePath);
                var cfg = JsonSerializer.Deserialize<AppConfig>(json, Opts);
                if (cfg is not null)
                {
                    // 早期版本的默认值，用户没改过就别让他一直连本机
                    if (string.IsNullOrWhiteSpace(cfg.ServerUrl)
                        || cfg.ServerUrl.Contains("127.0.0.1", StringComparison.Ordinal)
                        || cfg.ServerUrl.Contains("localhost", StringComparison.Ordinal))
                    {
                        cfg.ServerUrl = DefaultServerUrl;
                    }

                    // 0.70 是旧的「同题」阈值，会把题干类似的相邻题当成同一题吞掉
                    if (Math.Abs(cfg.ChangeThreshold - 0.70) < 0.001)
                        cfg.ChangeThreshold = 0.95;

                    // 0.85 是旧的题库命中阈值；服务端放宽了选项映射后，客户端同步下调
                    if (Math.Abs(cfg.HitThreshold - 0.85) < 0.001)
                        cfg.HitThreshold = 0.78;

                    return cfg;
                }
            }
        }
        catch
        {
            // 配置损坏时不要让程序起不来，退回默认值
        }
        return new AppConfig();
    }

    public void Save()
    {
        try
        {
            Directory.CreateDirectory(Dir);
            File.WriteAllText(FilePath, JsonSerializer.Serialize(this, Opts));
        }
        catch
        {
        }
    }

    /// <summary>跨天重置每日统计。</summary>
    public void RollDayIfNeeded()
    {
        var today = DateTime.Now.ToString("yyyy-MM-dd");
        if (TodayDate != today)
        {
            TodayDate = today;
            TodayCount = 0;
            TodayHit = 0;
        }
    }
}
