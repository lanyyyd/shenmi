using System.ComponentModel;
using System.Text.Json.Serialization;
using SteamEyaWinUI.Localization;

namespace SteamEyaWinUI.Models;

// ---------------- 服务端数据契约 ----------------

internal sealed class GroupFileDto
{
    [JsonPropertyName("id")]
    public int Id { get; set; }

    [JsonPropertyName("name")]
    public string? Name { get; set; }

    [JsonPropertyName("size")]
    public long Size { get; set; }

    [JsonPropertyName("downloads")]
    public int Downloads { get; set; }

    [JsonPropertyName("createdAt")]
    public long CreatedAt { get; set; }

    [JsonPropertyName("uploaderName")]
    public string? UploaderName { get; set; }

    [JsonPropertyName("canDelete")]
    public bool CanDelete { get; set; }

    /// <summary>站内相对下载地址（/api/chat/group-files/download/xxx）。</summary>
    [JsonPropertyName("url")]
    public string? Url { get; set; }
}

internal sealed class GroupFileListResponse
{
    [JsonPropertyName("ok")]
    public bool Ok { get; set; }

    [JsonPropertyName("error")]
    public string? Error { get; set; }

    [JsonPropertyName("files")]
    public List<GroupFileDto>? Files { get; set; }

    [JsonPropertyName("hasMore")]
    public bool HasMore { get; set; }

    [JsonPropertyName("nextOffset")]
    public int NextOffset { get; set; }
}

internal sealed class GroupFileInitRequest
{
    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("size")]
    public long Size { get; set; }
}

internal sealed class GroupFileInitResponse
{
    [JsonPropertyName("ok")]
    public bool Ok { get; set; }

    [JsonPropertyName("error")]
    public string? Error { get; set; }

    [JsonPropertyName("uploadId")]
    public string? UploadId { get; set; }

    [JsonPropertyName("chunkSize")]
    public int ChunkSize { get; set; }

    [JsonPropertyName("chunks")]
    public int Chunks { get; set; }
}

internal sealed class GroupFileCompleteResponse
{
    [JsonPropertyName("ok")]
    public bool Ok { get; set; }

    [JsonPropertyName("error")]
    public string? Error { get; set; }

    [JsonPropertyName("file")]
    public GroupFileDto? File { get; set; }
}

internal sealed class GroupFileSimpleResponse
{
    [JsonPropertyName("ok")]
    public bool Ok { get; set; }

    [JsonPropertyName("error")]
    public string? Error { get; set; }
}

[JsonSerializable(typeof(GroupFileListResponse))]
[JsonSerializable(typeof(GroupFileInitRequest))]
[JsonSerializable(typeof(GroupFileInitResponse))]
[JsonSerializable(typeof(GroupFileCompleteResponse))]
[JsonSerializable(typeof(GroupFileSimpleResponse))]
internal sealed partial class GroupFileJsonContext : JsonSerializerContext;

// ---------------- 视图模型 ----------------

/// <summary>群文件列表里的一行。</summary>
public sealed class GroupFileItem : INotifyPropertyChanged
{
    internal GroupFileItem(GroupFileDto dto)
    {
        Id = dto.Id;
        Name = string.IsNullOrWhiteSpace(dto.Name) ? "未命名文件" : dto.Name!;
        Size = dto.Size;
        SizeText = FormatSize(dto.Size);
        UploaderName = string.IsNullOrWhiteSpace(dto.UploaderName) ? "-" : dto.UploaderName!;
        Downloads = dto.Downloads;
        CanDelete = dto.CanDelete;
        Url = dto.Url ?? string.Empty;
        Glyph = MapGlyph(Name);

        if (dto.CreatedAt > 0)
        {
            var time = DateTimeOffset.FromUnixTimeMilliseconds(dto.CreatedAt).ToLocalTime();
            CreatedText = time.ToString("MM-dd HH:mm");
        }
        else
        {
            CreatedText = "-";
        }
    }

    public int Id { get; }

    public string Name { get; }

    public long Size { get; }

    public string SizeText { get; }

    public string UploaderName { get; }

    public int Downloads { get; }

    public string DownloadsText => Downloads.ToString();

    public string CreatedText { get; }

    public bool CanDelete { get; }

    public string Url { get; }

    public string Glyph { get; }

    public string DownloadText => Loc.T("GF_Download");

    public string DeleteText => Loc.T("GF_Delete");

    public event PropertyChangedEventHandler? PropertyChanged;

    internal void RefreshLocalizedText()
    {
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(DownloadText)));
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(DeleteText)));
    }

    internal static string FormatSize(long bytes) => bytes switch
    {
        < 0 => "-",
        < 1024 => $"{bytes} B",
        < 1024L * 1024 => $"{bytes / 1024.0:0.#} KB",
        < 1024L * 1024 * 1024 => $"{bytes / 1024.0 / 1024:0.#} MB",
        _ => $"{bytes / 1024.0 / 1024 / 1024:0.##} GB"
    };

    private static string MapGlyph(string name)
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
}

/// <summary>正在上传的一项：进度、速度、暂停/取消。</summary>
public sealed partial class GroupUploadItem : INotifyPropertyChanged
{
    private double _progress;
    private string _progressText = "0%";
    private string _speedText = "";
    private string _statusText;
    private bool _isPaused;

    internal GroupUploadItem(string path, string name, long size)
    {
        FilePath = path;
        FileName = name;
        Size = size;
        SizeText = GroupFileItem.FormatSize(size);
        _statusText = "";
    }

    public string FilePath { get; }

    public string FileName { get; }

    public long Size { get; }

    public string SizeText { get; }

    public double Progress => _progress;

    public string ProgressText => _progressText;

    public string SpeedText => _speedText;

    public string StatusText => _statusText;

    public bool IsPaused => _isPaused;

    public string PauseGlyph => _isPaused ? "\uE768" : "\uE769";

    public event PropertyChangedEventHandler? PropertyChanged;

    internal CancellationTokenSource Cts { get; } = new();

    internal ManualResetEventSlim Gate { get; } = new(true);

    internal string UploadId { get; set; } = "";

    internal int ChunkSize { get; set; }

    internal int NextChunk { get; set; }

    internal long SentBytes { get; set; }

    internal void SetProgress(double progress, string text)
    {
        _progress = Math.Clamp(progress, 0, 1);
        _progressText = text;
        Raise(nameof(Progress));
        Raise(nameof(ProgressText));
    }

    internal void SetSpeed(string text)
    {
        _speedText = text;
        Raise(nameof(SpeedText));
    }

    internal void SetStatus(string text)
    {
        _statusText = text;
        Raise(nameof(StatusText));
    }

    internal void TogglePause()
    {
        _isPaused = !_isPaused;
        if (_isPaused)
        {
            Gate.Reset();
        }
        else
        {
            Gate.Set();
        }

        Raise(nameof(IsPaused));
        Raise(nameof(PauseGlyph));
    }

    private void Raise(string name) =>
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(name));
}
