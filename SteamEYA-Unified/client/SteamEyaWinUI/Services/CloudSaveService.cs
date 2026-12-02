using System.Diagnostics;
using System.Net;
using System.Net.Http;
using System.Net.Http.Headers;
using System.Text;
using System.Text.Json;
using SteamEyaWinUI.Models;

namespace SteamEyaWinUI.Services;

/// <summary>云存档传输进度（阶段、已传字节、总字节、瞬时/平均速度）。</summary>
internal sealed record CloudTransferProgress(string Stage, long Bytes, long Total, double BytesPerSecond);

/// <summary>
/// 上传用的文件内容：边读文件边写入请求流，并上报进度。
/// 避免 <c>File.ReadAllBytes</c> 把大存档整个读进内存（2G 机器容易 OOM）。
/// </summary>
internal sealed class ProgressFileContent : HttpContent
{
    private const int BufferSize = 128 * 1024;
    private readonly string _path;
    private readonly long _length;
    private readonly IProgress<CloudTransferProgress>? _progress;

    public ProgressFileContent(string path, IProgress<CloudTransferProgress>? progress)
    {
        _path = path;
        _length = new FileInfo(path).Length;
        _progress = progress;
        Headers.ContentType = new MediaTypeHeaderValue("application/zip");
    }

    protected override Task SerializeToStreamAsync(Stream stream, TransportContext? context)
        => CopyAsync(stream, CancellationToken.None);

    protected override Task SerializeToStreamAsync(Stream stream, TransportContext? context, CancellationToken ct)
        => CopyAsync(stream, ct);

    protected override bool TryComputeLength(out long length)
    {
        // 返回真实长度，multipart 才能用 Content-Length 而不是 chunked，进度也才有分母。
        length = _length;
        return true;
    }

    private async Task CopyAsync(Stream target, CancellationToken ct)
    {
        await using var source = new FileStream(
            _path, FileMode.Open, FileAccess.Read, FileShare.Read, BufferSize,
            FileOptions.Asynchronous | FileOptions.SequentialScan);
        var buffer = new byte[BufferSize];
        long sent = 0;
        var started = Stopwatch.StartNew();
        var lastReportAt = TimeSpan.Zero;
        _progress?.Report(new CloudTransferProgress("正在上传", 0, _length, 0));

        int read;
        while ((read = await source.ReadAsync(buffer, ct)) > 0)
        {
            await target.WriteAsync(buffer.AsMemory(0, read), ct);
            sent += read;
            var elapsed = started.Elapsed;
            if (elapsed - lastReportAt >= TimeSpan.FromMilliseconds(300))
            {
                lastReportAt = elapsed;
                _progress?.Report(new CloudTransferProgress(
                    "正在上传", sent, _length, elapsed.TotalSeconds > 0 ? sent / elapsed.TotalSeconds : 0));
            }
        }

        var totalSeconds = started.Elapsed.TotalSeconds;
        _progress?.Report(new CloudTransferProgress(
            "正在上传", sent, _length, totalSeconds > 0 ? sent / totalSeconds : 0));
    }
}

/// <summary>统一网关的连接信息（登录成功后由登录流程写入 Token）。</summary>
internal static class CloudApi
{
    /// <summary>统一网关地址。生产走 chat.teatt.top（HTTPS + WebSocket 已验证可用）；离线模式指向本机。</summary>
    public static string BaseUrl { get; set; } = "https://chat.teatt.top";

    /// <summary>统一账号 JWT。未登录时为 null，仅离线/局域网功能可用。</summary>
    public static string? Token { get; set; }
}

/// <summary>云存档服务：调用统一网关 /api/save/* 。</summary>
internal sealed class CloudSaveService
{
    private static readonly HttpClient HttpClient = new();

    private static string Url(string path) => CloudApi.BaseUrl.TrimEnd('/') + path;

    private static HttpRequestMessage NewRequest(HttpMethod method, string path)
    {
        var req = new HttpRequestMessage(method, Url(path));
        if (!string.IsNullOrWhiteSpace(CloudApi.Token))
        {
            req.Headers.Authorization = new AuthenticationHeaderValue("Bearer", CloudApi.Token);
        }
        return req;
    }

    private static async Task<T> SendJsonAsync<T>(
        HttpRequestMessage req,
        System.Text.Json.Serialization.Metadata.JsonTypeInfo<T> typeInfo,
        CancellationToken ct)
    {
        using var resp = await HttpClient.SendAsync(req, ct);
        await using var stream = await resp.Content.ReadAsStreamAsync(ct);
        var value = await JsonSerializer.DeserializeAsync(stream, typeInfo, ct);
        return value!;
    }

    public async Task<CloudSaveListDto> ListAsync(string game, CancellationToken ct = default)
    {
        using var req = NewRequest(HttpMethod.Get, $"/api/save/list?game={Uri.EscapeDataString(game)}");
        return await SendJsonAsync(req, CloudSaveJsonContext.Default.CloudSaveListDto, ct);
    }

    public async Task<CloudSaveListDto> ListSharedAsync(string game, CancellationToken ct = default)
    {
        using var req = NewRequest(HttpMethod.Get, $"/api/save/shared?game={Uri.EscapeDataString(game)}");
        return await SendJsonAsync(req, CloudSaveJsonContext.Default.CloudSaveListDto, ct);
    }

    /// <summary>服务端已登记的游戏（内置 + 其他人加过的自定义游戏）。</summary>
    public async Task<CloudSaveGamesDto> GamesAsync(CancellationToken ct = default)
    {
        using var req = NewRequest(HttpMethod.Get, "/api/save/games");
        return await SendJsonAsync(req, CloudSaveJsonContext.Default.CloudSaveGamesDto, ct);
    }

    /// <summary>登记自定义游戏名；同名会返回已有 key（含内置游戏名）。</summary>
    public async Task<CloudSaveRegisterDto> RegisterGameAsync(
        string name, string? saveDir = null, CancellationToken ct = default)
    {
        using var req = NewRequest(HttpMethod.Post, "/api/save/games");
        // 用 JsonObject 手拼，避免为匿名对象新增源生成声明（AOT 下反射式序列化被禁用）。
        var json = new System.Text.Json.Nodes.JsonObject { ["name"] = name };
        if (!string.IsNullOrWhiteSpace(saveDir))
        {
            // 路径随游戏下发，别人还原时才知道该往哪个目录放。
            json["save_dir"] = saveDir;
        }

        req.Content = new StringContent(json.ToJsonString(), Encoding.UTF8, "application/json");
        return await SendJsonAsync(req, CloudSaveJsonContext.Default.CloudSaveRegisterDto, ct);
    }

    /// <param name="saveDir">
    /// 本机存档目录。首个上传者填的路径会被服务端记下，之后所有人还原都用这个路径。
    /// </param>
    public async Task<CloudSaveUploadDto> UploadAsync(
        string game, string zipPath, string? name, string? remark, string source,
        string? saveDir = null, IProgress<CloudTransferProgress>? progress = null,
        CancellationToken ct = default)
    {
        using var req = NewRequest(HttpMethod.Post, "/api/save/upload");
        using var form = new MultipartFormDataContent();
        form.Add(new StringContent(game), "game");
        form.Add(new StringContent(name ?? string.Empty), "name");
        form.Add(new StringContent(remark ?? string.Empty), "remark");
        form.Add(new StringContent(source), "source");
        if (!string.IsNullOrWhiteSpace(saveDir))
        {
            form.Add(new StringContent(saveDir), "save_dir");
        }

        form.Add(new ProgressFileContent(zipPath, progress), "file", Path.GetFileName(zipPath));
        req.Content = form;

        return await SendJsonAsync(req, CloudSaveJsonContext.Default.CloudSaveUploadDto, ct);
    }

    /// <summary>下载存档 zip 到指定文件路径；成功返回 true。</summary>
    public async Task<(bool ok, string? msg)> DownloadAsync(int id, string destFilePath, CancellationToken ct = default)
    {
        using var req = NewRequest(HttpMethod.Get, $"/api/save/download?id={id}");
        using var resp = await HttpClient.SendAsync(req, HttpCompletionOption.ResponseHeadersRead, ct);
        if (!resp.IsSuccessStatusCode)
        {
            return (false, $"下载失败：HTTP {(int)resp.StatusCode}");
        }

        Directory.CreateDirectory(Path.GetDirectoryName(destFilePath)!);
        await using (var src = await resp.Content.ReadAsStreamAsync(ct))
        await using (var dst = File.Create(destFilePath))
        {
            await src.CopyToAsync(dst, ct);
        }
        return (true, null);
    }

    /// <summary>获取带签名的临时下载地址（1 小时有效，供多线程下载器使用）。</summary>
    public async Task<CloudSaveDownloadUrlDto> DownloadUrlAsync(int id, CancellationToken ct = default)
    {
        using var req = NewRequest(HttpMethod.Get, $"/api/save/download-url?id={id}");
        return await SendJsonAsync(req, CloudSaveJsonContext.Default.CloudSaveDownloadUrlDto, ct);
    }

    /// <summary>
    /// 多线程下载存档到指定目录，返回实际下载到的文件路径。
    /// 存档 zip 通常较大，走 DownloadEngine 的 8 线程分段 + 断点续传。
    /// </summary>
    public async Task<(bool ok, string? path, string? msg)> DownloadFastAsync(
        int id, string directory, IProgress<CloudTransferProgress>? progress = null,
        CancellationToken ct = default)
    {
        try
        {
            var dto = await DownloadUrlAsync(id, ct);
            if (!dto.Ok || string.IsNullOrWhiteSpace(dto.Url))
            {
                return (false, null, dto.Msg ?? "获取下载地址失败");
            }

            var absolute = dto.Url.StartsWith("http", StringComparison.OrdinalIgnoreCase)
                ? dto.Url
                : Url(dto.Url);
            var engine = new DownloadEngine(absolute, directory, 8);
            var run = engine.RunAsync();
            // 多线程下载器只暴露进度快照，这里按节拍回报给界面（速度/进度/剩余时间）。
            while (!run.IsCompleted)
            {
                progress?.Report(new CloudTransferProgress(
                    "正在下载", engine.ReceivedBytes, engine.TotalBytes, engine.Speed));
                await Task.Delay(300, ct);
            }
            await run;
            progress?.Report(new CloudTransferProgress(
                "正在下载", engine.ReceivedBytes, engine.TotalBytes, engine.Speed));
            if (engine.Status == DownloadStatus.Completed && !string.IsNullOrWhiteSpace(engine.TargetPath))
            {
                return (true, engine.TargetPath, null);
            }
            return (false, null, engine.Error ?? "下载失败");
        }
        catch (Exception ex)
        {
            return (false, null, ex.Message);
        }
    }

    public async Task<CloudSaveActionDto> SetRemarkAsync(int id, string remark, CancellationToken ct = default)
    {
        var body = JsonSerializer.Serialize(new CloudSaveRemarkRequest { Id = id, Remark = remark },
            CloudSaveJsonContext.Default.CloudSaveRemarkRequest);
        using var req = NewRequest(HttpMethod.Post, "/api/save/remark");
        req.Content = new StringContent(body, Encoding.UTF8, "application/json");
        return await SendJsonAsync(req, CloudSaveJsonContext.Default.CloudSaveActionDto, ct);
    }

    public async Task<CloudSaveActionDto> ShareAsync(int[] ids, bool shared, CancellationToken ct = default)
    {
        var body = JsonSerializer.Serialize(new CloudSaveShareRequest { Ids = ids, Shared = shared },
            CloudSaveJsonContext.Default.CloudSaveShareRequest);
        using var req = NewRequest(HttpMethod.Post, "/api/save/share");
        req.Content = new StringContent(body, Encoding.UTF8, "application/json");
        return await SendJsonAsync(req, CloudSaveJsonContext.Default.CloudSaveActionDto, ct);
    }

    public async Task<CloudSaveActionDto> DeleteAsync(int[] ids, CancellationToken ct = default)
    {
        var body = JsonSerializer.Serialize(new CloudSaveDeleteRequest { Ids = ids },
            CloudSaveJsonContext.Default.CloudSaveDeleteRequest);
        using var req = NewRequest(HttpMethod.Post, "/api/save/delete");
        req.Content = new StringContent(body, Encoding.UTF8, "application/json");
        return await SendJsonAsync(req, CloudSaveJsonContext.Default.CloudSaveActionDto, ct);
    }
}