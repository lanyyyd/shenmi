using System.ComponentModel;
using System.Globalization;
using System.Text.Json;
using System.Text.Json.Serialization;
using SteamEyaWinUI.Localization;

namespace SteamEyaWinUI.Models;

// ---------------- 服务端（t.teatt.top / api.php）数据契约 ----------------

/// <summary>资源库列表接口 <c>api.php?t=&lt;时间戳&gt;</c> 的单条记录。</summary>
internal sealed class LibraryEntry
{
    // 新旧站点对 id 的类型不一致（有的返回数字、有的返回字符串），统一按字符串读。
    [JsonPropertyName("id")]
    [JsonConverter(typeof(FlexibleStringJsonConverter))]
    public string? Id { get; set; }

    [JsonPropertyName("title")]
    public string? Title { get; set; }

    /// <summary>下载直链（一般指向 xiazai.teatt.top，公开可下、支持 Range）。</summary>
    [JsonPropertyName("url")]
    public string? Url { get; set; }

    /// <summary>Font Awesome 类名，如 fa-download；客户端映射成系统图标。</summary>
    [JsonPropertyName("icon")]
    public string? Icon { get; set; }

    [JsonPropertyName("category")]
    public string? Category { get; set; }

    /// <summary>显示名。为空时用 title。</summary>
    [JsonPropertyName("display_name")]
    public string? DisplayName { get; set; }

    [JsonPropertyName("created_at")]
    public string? CreatedAt { get; set; }
}

/// <summary>兼容 JSON 里同一字段既是数字又是字符串的情况（资源 id）。</summary>
internal sealed class FlexibleStringJsonConverter : JsonConverter<string>
{
    public override string Read(ref Utf8JsonReader reader, Type typeToConvert, JsonSerializerOptions options)
    {
        return reader.TokenType switch
        {
            JsonTokenType.String => reader.GetString() ?? string.Empty,
            JsonTokenType.Number => reader.TryGetInt64(out var value)
                ? value.ToString(CultureInfo.InvariantCulture)
                : reader.GetDouble().ToString(CultureInfo.InvariantCulture),
            JsonTokenType.Null => string.Empty,
            _ => throw new JsonException($"不支持的 id 类型：{reader.TokenType}")
        };
    }

    public override void Write(Utf8JsonWriter writer, string value, JsonSerializerOptions options) =>
        writer.WriteStringValue(value);
}

internal sealed class LibraryCategoryEntry
{
    [JsonPropertyName("category")]
    public string? Category { get; set; }

    [JsonPropertyName("sort_order")]
    public string? SortOrder { get; set; }
}

internal sealed class LibraryListResponse
{
    [JsonPropertyName("status")]
    public string? Status { get; set; }

    [JsonPropertyName("data")]
    public List<LibraryEntry>? Data { get; set; }
}

internal sealed class LibraryCategoryResponse
{
    [JsonPropertyName("status")]
    public string? Status { get; set; }

    [JsonPropertyName("data")]
    public List<LibraryCategoryEntry>? Data { get; set; }
}

/// <summary>api.php?action=sources&amp;id=xxx：下载渠道详情（本地 / 备用）。</summary>
internal sealed class LibrarySourcesResponse
{
    [JsonPropertyName("status")]
    public string? Status { get; set; }

    [JsonPropertyName("data")]
    public LibrarySourceData? Data { get; set; }
}

internal sealed class LibrarySourceData
{
    [JsonPropertyName("local")]
    public LibrarySourceChannel? Local { get; set; }

    [JsonPropertyName("openlist")]
    public LibrarySourceChannel? OpenList { get; set; }
}

internal sealed class LibrarySourceChannel
{
    [JsonPropertyName("status")]
    public string? Status { get; set; }

    [JsonPropertyName("url")]
    public string? Url { get; set; }
}

/// <summary>落盘缓存：站点打不开或断网时用上一次的成功结果。</summary>
internal sealed class LibraryCacheDocument
{
    [JsonPropertyName("syncedAt")]
    public long SyncedAt { get; set; }

    [JsonPropertyName("items")]
    public List<LibraryEntry> Items { get; set; } = [];

    [JsonPropertyName("categories")]
    public List<string> Categories { get; set; } = [];
}

// ---------------- OpenList（Alist v3 兼容）数据契约 ----------------

/// <summary>POST /api/fs/list 的请求体。</summary>
internal sealed class OpenListListRequest
{
    [JsonPropertyName("path")]
    public string Path { get; set; } = "/";

    [JsonPropertyName("password")]
    public string Password { get; set; } = "";

    [JsonPropertyName("page")]
    public int Page { get; set; } = 1;

    [JsonPropertyName("per_page")]
    public int PerPage { get; set; }

    [JsonPropertyName("refresh")]
    public bool Refresh { get; set; }
}

internal sealed class OpenListListResponse
{
    [JsonPropertyName("code")]
    public int Code { get; set; }

    [JsonPropertyName("message")]
    public string? Message { get; set; }

    [JsonPropertyName("data")]
    public OpenListListData? Data { get; set; }
}

internal sealed class OpenListListData
{
    [JsonPropertyName("content")]
    public List<OpenListEntry>? Content { get; set; }

    [JsonPropertyName("total")]
    public int Total { get; set; }

    [JsonPropertyName("write")]
    public bool Write { get; set; }
}

/// <summary>POST /api/fs/get 的请求体：拿单个文件的真实下载地址。</summary>
internal sealed class OpenListGetRequest
{
    [JsonPropertyName("path")]
    public string Path { get; set; } = "/";

    [JsonPropertyName("password")]
    public string Password { get; set; } = "";
}

internal sealed class OpenListGetResponse
{
    [JsonPropertyName("code")]
    public int Code { get; set; }

    [JsonPropertyName("message")]
    public string? Message { get; set; }

    [JsonPropertyName("data")]
    public OpenListGetData? Data { get; set; }
}

internal sealed class OpenListGetData
{
    [JsonPropertyName("name")]
    public string? Name { get; set; }

    [JsonPropertyName("is_dir")]
    public bool IsDir { get; set; }

    /// <summary>存储方直链（可能是带时效签名的 CDN 地址）；本地存储可能为空。</summary>
    [JsonPropertyName("raw_url")]
    public string? RawUrl { get; set; }
}

internal sealed class OpenListEntry
{
    [JsonPropertyName("name")]
    public string? Name { get; set; }

    [JsonPropertyName("size")]
    public long Size { get; set; }

    [JsonPropertyName("is_dir")]
    public bool IsDir { get; set; }

    [JsonPropertyName("modified")]
    public string? Modified { get; set; }

    [JsonPropertyName("created")]
    public string? Created { get; set; }

    [JsonPropertyName("sign")]
    public string? Sign { get; set; }
}

// ---------------- 视图模型 ----------------

/// <summary>卡片上的下载按钮状态。</summary>
public enum LibraryDownloadState
{
    /// <summary>可以点「下载」。</summary>
    Idle,

    /// <summary>已经在百宝箱的下载队列里（含正在下载）。</summary>
    InQueue
}

/// <summary>
/// 资源卡片。字段都在构造时算好，避免绑定层反复做字符串拼装；
/// 只有下载状态会变，因此只对它触发通知。
/// </summary>
public sealed partial class LibraryResourceItem : INotifyPropertyChanged
{
    private LibraryDownloadState _state;
    private readonly bool _isFolder;

    internal LibraryResourceItem(LibraryEntry entry)
    {
        Id = entry.Id ?? string.Empty;
        Title = string.IsNullOrWhiteSpace(entry.DisplayName) ? (entry.Title ?? string.Empty) : entry.DisplayName!;
        Url = entry.Url ?? string.Empty;
        Category = string.IsNullOrWhiteSpace(entry.Category) ? string.Empty : entry.Category!;
        Glyph = MapGlyph(entry.Icon);
        FullPath = string.Empty;

        var day = FormatDay(entry.CreatedAt);
        DetailText = string.IsNullOrEmpty(Category) ? day : (string.IsNullOrEmpty(day) ? Category : $"{Category} · {day}");
    }

    /// <summary>OpenList 条目：文件夹可进入，文件直接下载。</summary>
    internal LibraryResourceItem(OpenListEntry entry, string fullPath, string downloadUrl)
    {
        _isFolder = entry.IsDir;
        Id = fullPath;
        FullPath = fullPath;
        Title = entry.Name ?? string.Empty;
        Url = _isFolder ? string.Empty : downloadUrl;
        Category = string.Empty;
        Glyph = _isFolder ? "\uE8B7" : MapExtensionGlyph(Title);

        if (_isFolder)
        {
            DetailText = Loc.T("Lib_Detail_Folder");
            return;
        }

        var day = FormatDay(entry.Modified);
        var size = FormatSize(entry.Size);
        DetailText = string.IsNullOrEmpty(day) ? size : $"{size} · {day}";
    }

    public string Id { get; }

    public string Title { get; }

    /// <summary>下载地址；OpenList 文件在点击下载时会被替换成存储方直链。</summary>
    public string Url { get; private set; }

    /// <summary>OpenList 中的完整路径；官方资源库条目为空。</summary>
    public string FullPath { get; }

    public bool IsFolder => _isFolder;

    /// <summary>是否已经解析过下载渠道（备用/普通），避免每次点击都请求 sources。</summary>
    internal bool HasResolvedUrl { get; private set; }

    /// <summary>解析出真实下载地址后写回，下载状态按它匹配队列。</summary>
    internal void SetResolvedUrl(string url)
    {
        Url = url;
        HasResolvedUrl = true;
    }

    public string Category { get; }

    /// <summary>「分类 · MM-DD」。</summary>
    public string DetailText { get; }

    /// <summary>Segoe Fluent Icons 字形。</summary>
    public string Glyph { get; }

    public LibraryDownloadState State => _state;

    public string ActionText => _isFolder
        ? Loc.T("Lib_Action_Open")
        : _state == LibraryDownloadState.InQueue
            ? Loc.T("Lib_Action_Queued")
            : Loc.T("Lib_Action_Download");

    public bool CanDownload => !_isFolder && _state == LibraryDownloadState.Idle;

    public event PropertyChangedEventHandler? PropertyChanged;

    internal void SetState(LibraryDownloadState state)
    {
        if (_state == state)
        {
            return;
        }

        _state = state;
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(State)));
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(ActionText)));
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(CanDownload)));
    }

    /// <summary>语言切换后刷新按钮文案（文件夹的「文件夹」说明也要跟着换）。</summary>
    internal void RefreshLocalizedText()
    {
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(ActionText)));
        if (_isFolder)
        {
            PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(DetailText)));
        }
    }

    private static string FormatSize(long bytes) => bytes switch
    {
        < 0 => string.Empty,
        < 1024 => $"{bytes} B",
        < 1024L * 1024 => $"{bytes / 1024.0:0.#} KB",
        < 1024L * 1024 * 1024 => $"{bytes / 1024.0 / 1024:0.#} MB",
        _ => $"{bytes / 1024.0 / 1024 / 1024:0.##} GB"
    };

    /// <summary>按扩展名挑图标；OpenList 没有 Font Awesome 图标字段。</summary>
    private static string MapExtensionGlyph(string name)
    {
        return System.IO.Path.GetExtension(name).ToLowerInvariant() switch
        {
            ".mp4" or ".mkv" or ".avi" or ".mov" or ".wmv" or ".webm" or ".flv" or ".ts" or ".m4v" => "\uE714",
            ".mp3" or ".flac" or ".wav" or ".aac" or ".ogg" or ".m4a" => "\uE8D6",
            ".jpg" or ".jpeg" or ".png" or ".gif" or ".webp" or ".bmp" => "\uEB9F",
            ".zip" or ".rar" or ".7z" or ".tar" or ".gz" or ".xz" => "\uE8B7",
            ".exe" or ".msi" => "\uE896",
            _ => "\uE8A5"
        };
    }

    private static string FormatDay(string? createdAt)
    {
        // 站点给的是 "2026-10-20 21:17:31"；取 MM-DD 即可，卡片上没空间放年份。
        if (string.IsNullOrWhiteSpace(createdAt) || createdAt.Length < 10)
        {
            return string.Empty;
        }

        return createdAt.Substring(5, 5);
    }

    /// <summary>站点存的是 Font Awesome 类名，映射到 Segoe Fluent Icons。</summary>
    private static string MapGlyph(string? icon)
    {
        var name = (icon ?? string.Empty).ToLowerInvariant();

        if (name.Contains("gamepad") || name.Contains("game")) return "\uE7FC";   // Game
        if (name.Contains("video") || name.Contains("film") || name.Contains("play")) return "\uE714"; // Video
        if (name.Contains("music") || name.Contains("audio")) return "\uE8D6";    // MusicInfo
        if (name.Contains("image") || name.Contains("photo")) return "\uEB9F";    // Photo
        if (name.Contains("folder") || name.Contains("archive")) return "\uE8B7"; // Folder
        if (name.Contains("book") || name.Contains("file-text")) return "\uE8A5"; // Document
        if (name.Contains("download") || name.Contains("cloud")) return "\uE896"; // Download
        if (name.Contains("link")) return "\uE71B";                              // Link
        return "\uE8A5";                                                          // Document（默认）
    }
}

/// <summary>源生成 JSON 上下文（项目禁用反射式序列化，AOT 下必须走这里）。</summary>
[JsonSerializable(typeof(LibraryListResponse))]
[JsonSerializable(typeof(LibraryCategoryResponse))]
[JsonSerializable(typeof(LibraryCacheDocument))]
[JsonSerializable(typeof(LibrarySourcesResponse))]
[JsonSerializable(typeof(OpenListListRequest))]
[JsonSerializable(typeof(OpenListListResponse))]
[JsonSerializable(typeof(OpenListGetRequest))]
[JsonSerializable(typeof(OpenListGetResponse))]
internal sealed partial class LibraryJsonContext : JsonSerializerContext;
