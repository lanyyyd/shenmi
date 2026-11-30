using System.Net.Http;
using System.Text;
using System.Text.Json;
using SteamEyaWinUI.Models;

namespace SteamEyaWinUI.Services;

internal sealed class OpenListSnapshot
{
    /// <summary>规范化后的目录路径（以 / 开头、无尾斜杠）。</summary>
    public string Path { get; init; } = "/";

    public IReadOnlyList<LibraryResourceItem> Items { get; init; } = [];
}

/// <summary>
/// OpenList（Alist v3 兼容）目录读取。只走公开只读接口：
/// <c>POST /api/fs/list</c> 列目录，下载直链 <c>/d/...</c> 直接交给百宝箱下载引擎。
/// 若站点开启了签名直链，列表里的 sign 会拼到下载地址上。
/// </summary>
internal static class OpenListService
{
    private static readonly HttpClient Http = new()
    {
        Timeout = TimeSpan.FromSeconds(15)
    };

    public static string NormalizeBaseUrl(string? url) => (url ?? string.Empty).Trim().TrimEnd('/');

    /// <summary>统一成 /a/b 形式；空或不合法的相对路径一律落到根目录。</summary>
    public static string NormalizePath(string? path)
    {
        if (string.IsNullOrWhiteSpace(path))
        {
            return "/";
        }

        var normalized = path.Trim();
        if (!normalized.StartsWith('/'))
        {
            normalized = "/" + normalized;
        }

        normalized = normalized.TrimEnd('/');
        return normalized.Length == 0 ? "/" : normalized;
    }

    /// <summary>拼下载直链：/d + URL 编码后的路径（中文/空格文件名必须编码）。</summary>
    public static string BuildDownloadUrl(string baseUrl, string fullPath, string? sign)
    {
        var url = NormalizeBaseUrl(baseUrl) + "/d" + EncodePath(fullPath);
        if (!string.IsNullOrWhiteSpace(sign))
        {
            url += "?sign=" + Uri.EscapeDataString(sign);
        }

        return url;
    }

    public static async Task<OpenListSnapshot> ListAsync(
        string baseUrl,
        string path,
        CancellationToken cancellationToken = default)
    {
        var normalizedBase = NormalizeBaseUrl(baseUrl);
        if (normalizedBase.Length == 0)
        {
            throw new InvalidOperationException("没有配置 OpenList 地址");
        }

        var targetPath = NormalizePath(path);
        var requestBody = new OpenListListRequest { Path = targetPath };

        using var request = new HttpRequestMessage(HttpMethod.Post, normalizedBase + "/api/fs/list")
        {
            Content = new StringContent(
                JsonSerializer.Serialize(requestBody, LibraryJsonContext.Default.OpenListListRequest),
                Encoding.UTF8,
                "application/json")
        };
        request.Headers.UserAgent.ParseAdd("TeaTT-Pocket/1.0");
        request.Headers.Accept.ParseAdd("application/json");

        using var response = await Http
            .SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cancellationToken)
            .ConfigureAwait(false);

        if (!response.IsSuccessStatusCode)
        {
            throw new HttpRequestException($"{(int)response.StatusCode} {response.ReasonPhrase}");
        }

        await using var stream = await response.Content
            .ReadAsStreamAsync(cancellationToken)
            .ConfigureAwait(false);

        var payload = await JsonSerializer
            .DeserializeAsync(stream, LibraryJsonContext.Default.OpenListListResponse, cancellationToken)
            .ConfigureAwait(false);

        if (payload is null)
        {
            throw new InvalidOperationException("OpenList 没有返回有效数据");
        }

        if (payload.Code != 200)
        {
            throw new InvalidOperationException(
                string.IsNullOrWhiteSpace(payload.Message) ? $"code={payload.Code}" : payload.Message!);
        }

        var items = (payload.Data?.Content ?? [])
            .Where(entry => !string.IsNullOrWhiteSpace(entry.Name))
            .OrderByDescending(entry => entry.IsDir)
            .ThenBy(entry => entry.Name, StringComparer.OrdinalIgnoreCase)
            .Select(entry =>
            {
                var fullPath = targetPath == "/" ? "/" + entry.Name : targetPath + "/" + entry.Name;
                return new LibraryResourceItem(
                    entry,
                    fullPath,
                    BuildDownloadUrl(normalizedBase, fullPath, entry.Sign));
            })
            .ToArray();

        return new OpenListSnapshot { Path = targetPath, Items = items };
    }

    /// <summary>
    /// 点击下载时用 /api/fs/get 取存储方直链（raw_url）。
    /// 部分站点的 /d 代理对游客返回 401，而 raw_url 是云存储的签名直链，支持 Range；
    /// 取不到（例如本地存储）时退回 /d 直链。
    /// </summary>
    public static async Task<string> ResolveDownloadUrlAsync(
        string baseUrl,
        string path,
        CancellationToken cancellationToken = default)
    {
        var normalizedBase = NormalizeBaseUrl(baseUrl);
        if (normalizedBase.Length == 0)
        {
            throw new InvalidOperationException("没有配置 OpenList 地址");
        }

        var targetPath = NormalizePath(path);
        var requestBody = new OpenListGetRequest { Path = targetPath };

        using var request = new HttpRequestMessage(HttpMethod.Post, normalizedBase + "/api/fs/get")
        {
            Content = new StringContent(
                JsonSerializer.Serialize(requestBody, LibraryJsonContext.Default.OpenListGetRequest),
                Encoding.UTF8,
                "application/json")
        };
        request.Headers.UserAgent.ParseAdd("TeaTT-Pocket/1.0");
        request.Headers.Accept.ParseAdd("application/json");

        using var response = await Http
            .SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cancellationToken)
            .ConfigureAwait(false);

        if (!response.IsSuccessStatusCode)
        {
            throw new HttpRequestException($"{(int)response.StatusCode} {response.ReasonPhrase}");
        }

        await using var stream = await response.Content
            .ReadAsStreamAsync(cancellationToken)
            .ConfigureAwait(false);

        var payload = await JsonSerializer
            .DeserializeAsync(stream, LibraryJsonContext.Default.OpenListGetResponse, cancellationToken)
            .ConfigureAwait(false);

        if (payload is null)
        {
            throw new InvalidOperationException("OpenList 没有返回有效数据");
        }

        if (payload.Code != 200)
        {
            throw new InvalidOperationException(
                string.IsNullOrWhiteSpace(payload.Message) ? $"code={payload.Code}" : payload.Message!);
        }

        var rawUrl = payload.Data?.RawUrl;
        return string.IsNullOrWhiteSpace(rawUrl)
            ? BuildDownloadUrl(normalizedBase, targetPath, null)
            : rawUrl!;
    }

    private static string EncodePath(string path)
    {
        if (string.IsNullOrEmpty(path) || path == "/")
        {
            return "/";
        }

        var segments = path
            .Split('/', StringSplitOptions.RemoveEmptyEntries)
            .Select(Uri.EscapeDataString);

        return "/" + string.Join("/", segments);
    }
}
