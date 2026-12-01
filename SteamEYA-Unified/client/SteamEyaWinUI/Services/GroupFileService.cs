using System.Net.Http;
using System.Net.Http.Headers;
using System.Text;
using System.Text.Json;
using SteamEyaWinUI.Models;

namespace SteamEyaWinUI.Services;

/// <summary>
/// 群文件接口：列表 / 分片上传 / 完成 / 删除。
/// 下载不走这里，页面直接把站内下载地址交给百宝箱下载引擎。
/// </summary>
internal static class GroupFileService
{
    /// <summary>分片 8MB，慢网下一片也可能超过一分钟，超时放宽。</summary>
    private static readonly HttpClient Http = new()
    {
        Timeout = TimeSpan.FromMinutes(5)
    };

    private static string Base => SessionState.BaseUrl.TrimEnd('/');

    public static async Task<GroupFileListResponse> ListAsync(
        string keyword, int offset, int limit, CancellationToken cancellationToken = default)
    {
        var url = $"{Base}/api/chat/group-files?offset={offset}&limit={limit}";
        if (!string.IsNullOrWhiteSpace(keyword))
        {
            url += "&keyword=" + Uri.EscapeDataString(keyword);
        }

        using var request = NewRequest(HttpMethod.Get, url);
        using var response = await Http
            .SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cancellationToken)
            .ConfigureAwait(false);

        return await ReadAsync(response, GroupFileJsonContext.Default.GroupFileListResponse, cancellationToken)
            .ConfigureAwait(false);
    }

    public static async Task<GroupFileInitResponse> InitAsync(
        string name, long size, CancellationToken cancellationToken = default)
    {
        var body = new GroupFileInitRequest { Name = name, Size = size };
        using var request = NewRequest(HttpMethod.Post, Base + "/api/chat/group-files/upload/init");
        request.Content = new StringContent(
            JsonSerializer.Serialize(body, GroupFileJsonContext.Default.GroupFileInitRequest),
            Encoding.UTF8,
            "application/json");

        using var response = await Http
            .SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cancellationToken)
            .ConfigureAwait(false);

        return await ReadAsync(response, GroupFileJsonContext.Default.GroupFileInitResponse, cancellationToken)
            .ConfigureAwait(false);
    }

    public static async Task<GroupFileSimpleResponse> UploadChunkAsync(
        string uploadId, int index, byte[] buffer, int count, CancellationToken cancellationToken = default)
    {
        using var request = NewRequest(
            HttpMethod.Put, $"{Base}/api/chat/group-files/upload/{uploadId}/{index}");

        var content = new ByteArrayContent(buffer, 0, count);
        content.Headers.ContentType = new MediaTypeHeaderValue("application/octet-stream");
        request.Content = content;

        using var response = await Http
            .SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cancellationToken)
            .ConfigureAwait(false);

        return await ReadAsync(response, GroupFileJsonContext.Default.GroupFileSimpleResponse, cancellationToken)
            .ConfigureAwait(false);
    }

    public static async Task<GroupFileCompleteResponse> CompleteAsync(
        string uploadId, CancellationToken cancellationToken = default)
    {
        using var request = NewRequest(
            HttpMethod.Post, $"{Base}/api/chat/group-files/upload/{uploadId}/complete");

        using var response = await Http
            .SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cancellationToken)
            .ConfigureAwait(false);

        return await ReadAsync(response, GroupFileJsonContext.Default.GroupFileCompleteResponse, cancellationToken)
            .ConfigureAwait(false);
    }

    public static async Task DeleteAsync(int fileId, CancellationToken cancellationToken = default)
    {
        using var request = NewRequest(
            HttpMethod.Delete, $"{Base}/api/chat/group-files/{fileId}");

        using var response = await Http
            .SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cancellationToken)
            .ConfigureAwait(false);

        await ReadAsync(response, GroupFileJsonContext.Default.GroupFileSimpleResponse, cancellationToken)
            .ConfigureAwait(false);
    }

    private static HttpRequestMessage NewRequest(HttpMethod method, string url)
    {
        var request = new HttpRequestMessage(method, url);
        request.Headers.UserAgent.ParseAdd("TeaTT-Pocket/1.0");
        if (!string.IsNullOrWhiteSpace(SessionState.Token))
        {
            request.Headers.Authorization = new AuthenticationHeaderValue("Bearer", SessionState.Token);
        }

        return request;
    }

    private static async Task<T> ReadAsync<T>(
        HttpResponseMessage response,
        System.Text.Json.Serialization.Metadata.JsonTypeInfo<T> typeInfo,
        CancellationToken cancellationToken)
        where T : class
    {
        await using var stream = await response.Content
            .ReadAsStreamAsync(cancellationToken)
            .ConfigureAwait(false);

        T? dto;
        try
        {
            dto = await JsonSerializer
                .DeserializeAsync(stream, typeInfo, cancellationToken)
                .ConfigureAwait(false);
        }
        catch (JsonException)
        {
            dto = null;
        }

        if (dto is null)
        {
            throw new InvalidOperationException($"服务器返回异常（HTTP {(int)response.StatusCode}）");
        }

        var ok = dto switch
        {
            GroupFileListResponse list => list.Ok,
            GroupFileInitResponse init => init.Ok,
            GroupFileCompleteResponse complete => complete.Ok,
            GroupFileSimpleResponse simple => simple.Ok,
            _ => true
        };
        var error = dto switch
        {
            GroupFileListResponse list => list.Error,
            GroupFileInitResponse init => init.Error,
            GroupFileCompleteResponse complete => complete.Error,
            GroupFileSimpleResponse simple => simple.Error,
            _ => null
        };

        if (!ok)
        {
            throw new InvalidOperationException(string.IsNullOrWhiteSpace(error)
                ? $"HTTP {(int)response.StatusCode} {response.ReasonPhrase}"
                : error!);
        }

        return dto;
    }
}
