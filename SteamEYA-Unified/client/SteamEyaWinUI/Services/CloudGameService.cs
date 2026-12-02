using System.Net.Http;
using System.Net.Http.Headers;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;
using SteamEyaWinUI.Models;

namespace SteamEyaWinUI.Services;

/// <summary>云游戏：云端 Cookie 接口 + 本地引擎（Selenium）调用。</summary>
internal sealed class CloudGameService
{
    private static readonly HttpClient HttpClient = new() { Timeout = TimeSpan.FromSeconds(90) };

    /// <summary>支持的云游戏目标。</summary>
    public static readonly (string Key, string Name)[] Games =
    [
        ("genshin", "原神"),
        ("starrail", "星穹铁道"),
        ("yihuan", "异环"),
        ("bilibili", "哔哩哔哩")
    ];

    /// <summary>
    /// 运行时已知的 key → 显示名（内置 + 服务端返回的自定义游戏）。
    /// 页面刷新列表时写入，供「我的账号」等只拿到 key 的地方反查。
    /// </summary>
    private static readonly System.Collections.Concurrent.ConcurrentDictionary<string, string> KnownNames =
        new(StringComparer.Ordinal);

    /// <summary>把服务端返回的游戏列表登记进来，后续按 key 反查显示名。</summary>
    internal static void RememberGames(IEnumerable<CloudGameItemDto> games)
    {
        foreach (var game in games)
        {
            if (!string.IsNullOrWhiteSpace(game.Key) && !string.IsNullOrWhiteSpace(game.Name))
            {
                KnownNames[game.Key] = game.Name;
            }
        }
    }

    /// <summary>key → 显示名；未知就直接返回 key，不再拼「自定义游戏」之类占位。</summary>
    public static string DisplayName(string key)
    {
        if (string.IsNullOrWhiteSpace(key))
        {
            return string.Empty;
        }

        if (KnownNames.TryGetValue(key, out var name))
        {
            return name;
        }

        foreach (var (k, n) in Games)
        {
            if (string.Equals(k, key, StringComparison.Ordinal))
            {
                return n;
            }
        }

        return key;
    }

    private static HttpRequestMessage Auth(HttpMethod method, string path)
    {
        var req = new HttpRequestMessage(method, SessionState.BaseUrl.TrimEnd('/') + path);
        if (!string.IsNullOrWhiteSpace(SessionState.Token))
        {
            req.Headers.Authorization = new AuthenticationHeaderValue("Bearer", SessionState.Token);
        }
        return req;
    }

    private static async Task<T?> SendAsync<T>(
        HttpRequestMessage req,
        System.Text.Json.Serialization.Metadata.JsonTypeInfo<T> typeInfo,
        CancellationToken ct)
    {
        using var resp = await HttpClient.SendAsync(req, ct);
        await using var stream = await resp.Content.ReadAsStreamAsync(ct);
        return await JsonSerializer.DeserializeAsync(stream, typeInfo, ct);
    }

    // ---------------- 游戏列表 ----------------

    /// <summary>拉取可见游戏：内置 + 其他人已公开的自定义游戏 + 自己创建的。</summary>
    public async Task<CloudGamesDto> GamesAsync(CancellationToken ct = default)
        => await SendAsync(Auth(HttpMethod.Get, "/api/cloud/games"),
               CloudApiJsonContext.Default.CloudGamesDto, ct) ?? new CloudGamesDto();

    /// <summary>新增自定义游戏（地址由服务端补全 https://）。</summary>
    public async Task<CloudCreateGameDto?> CreateGameAsync(string name, string url, CancellationToken ct = default)
    {
        var json = new JsonObject { ["name"] = name, ["url"] = url }.ToJsonString();
        var req = Auth(HttpMethod.Post, "/api/cloud/games");
        req.Content = new StringContent(json, Encoding.UTF8, "application/json");
        return await SendAsync(req, CloudApiJsonContext.Default.CloudCreateGameDto, ct);
    }

    // ---------------- 云端 Cookie ----------------
    /// <summary>我的云账号；默认附带别人分享给我的账号（只读、可直接上号）。</summary>
    public async Task<CloudMyDto> MyAsync(bool includeShared = true, CancellationToken ct = default)
        => await SendAsync(Auth(HttpMethod.Get,
               "/api/cloud/my" + (includeShared ? "?include_shared=1" : string.Empty)),
               CloudApiJsonContext.Default.CloudMyDto, ct) ?? new CloudMyDto();

    /// <summary>下载指定账号的 Cookie；uid 为空时服务端取该游戏最近上传的一条。</summary>
    public async Task<CloudDownloadDto> DownloadAsync(string game, string uid = "", int owner = 0, CancellationToken ct = default)
    {
        var query = $"/api/cloud/download?game={Uri.EscapeDataString(game)}";
        if (!string.IsNullOrEmpty(uid))
        {
            query += $"&uid={Uri.EscapeDataString(uid)}";
        }
        if (owner > 0)
        {
            query += $"&owner={owner}";
        }
        return await SendAsync(Auth(HttpMethod.Get, query),
            CloudApiJsonContext.Default.CloudDownloadDto, ct) ?? new CloudDownloadDto();
    }

    /// <summary>检测指定账号；uid 为空时检测该游戏最近上传的一条。</summary>
    public async Task<CloudActionResultDto> CheckAsync(string game, string uid = "", CancellationToken ct = default)
    {
        var obj = new JsonObject { ["game"] = game };
        if (!string.IsNullOrEmpty(uid))
        {
            obj["uid"] = uid;
        }
        var json = obj.ToJsonString();
        using var req = Auth(HttpMethod.Post, "/api/cloud/check");
        req.Content = new StringContent(json, Encoding.UTF8, "application/json");
        return await SendAsync(req, CloudApiJsonContext.Default.CloudActionResultDto, ct) ?? new CloudActionResultDto();
    }

    /// <summary>上号前查这个账号是否已经有人在玩；没人玩返回 null。</summary>
    public async Task<CloudPlayerDto?> PlayingAsync(string game, string uid = "", CancellationToken ct = default)
    {
        var query = $"/api/cloud/playing?game={Uri.EscapeDataString(game)}";
        if (!string.IsNullOrEmpty(uid))
        {
            query += $"&uid={Uri.EscapeDataString(uid)}";
        }
        var dto = await SendAsync(Auth(HttpMethod.Get, query),
            CloudApiJsonContext.Default.CloudPlayingDto, ct);
        return dto?.Playing;
    }

    // ---------------- 账号分享 ----------------

    /// <summary>可分享的用户列表（不含自己、停用账号和 AI）。</summary>
    public async Task<List<CloudUserDto>> ShareUsersAsync(CancellationToken ct = default)
    {
        var dto = await SendAsync(Auth(HttpMethod.Get, "/api/cloud/share/users"),
            CloudApiJsonContext.Default.CloudShareUsersDto, ct);
        return dto?.Users ?? [];
    }

    /// <summary>某个账号当前分享给了谁（弹窗回显与取消勾选都用它）。</summary>
    public async Task<List<CloudUserDto>> ShareTargetsAsync(string game, string uid, CancellationToken ct = default)
    {
        var path = $"/api/cloud/share?game={Uri.EscapeDataString(game)}&uid={Uri.EscapeDataString(uid)}";
        var dto = await SendAsync(Auth(HttpMethod.Get, path),
            CloudApiJsonContext.Default.CloudShareUsersDto, ct);
        return dto?.Users ?? [];
    }

    /// <summary>整组保存分享对象：传空数组等于取消该账号的全部分享。</summary>
    public async Task<CloudShareSaveDto> SaveSharesAsync(
        string game, string uid, IEnumerable<int> userIds, CancellationToken ct = default)
    {
        var ids = new JsonArray();
        foreach (var id in userIds)
        {
            ids.Add(JsonValue.Create(id)!);
        }
        var obj = new JsonObject { ["game"] = game, ["uid"] = uid, ["user_ids"] = ids };
        using var req = Auth(HttpMethod.Post, "/api/cloud/share");
        req.Content = new StringContent(obj.ToJsonString(), Encoding.UTF8, "application/json");
        return await SendAsync(req, CloudApiJsonContext.Default.CloudShareSaveDto, ct)
               ?? new CloudShareSaveDto();
    }

    public async Task<CloudActionResultDto> UploadAsync(
        string game, JsonElement cookies, string comboToken, bool? valid = null,
        CancellationToken ct = default)
    {
        var obj = new JsonObject
        {
            ["game"] = game,
            ["combo_token"] = comboToken,
            ["cookies"] = JsonNode.Parse(cookies.GetRawText())
        };
        // 本地浏览器已确认登录时带上 valid=true，避免服务端 HTTP 探测失败把账号标成失效。
        if (valid is { } hint)
        {
            obj["valid"] = hint;
        }
        using var req = Auth(HttpMethod.Post, "/api/cloud/upload");
        req.Content = new StringContent(obj.ToJsonString(), Encoding.UTF8, "application/json");
        return await SendAsync(req, CloudApiJsonContext.Default.CloudActionResultDto, ct) ?? new CloudActionResultDto();
    }

    // ---------------- Cookie 过期提醒（PushPlus 扫码绑定） ----------------
    /// <summary>查询当前账号的提醒绑定状态。</summary>
    public async Task<ExpiryPushStatusDto> ExpiryPushStatusAsync(CancellationToken ct = default)
        => await SendAsync(Auth(HttpMethod.Get, "/api/cloud/expiry-push"),
            CloudApiJsonContext.Default.ExpiryPushStatusDto, ct) ?? new ExpiryPushStatusDto();

    /// <summary>生成一次性个人二维码（微信扫码后自动绑定，无需填 token）。</summary>
    public async Task<ExpiryPushQrDto> ExpiryPushQrAsync(CancellationToken ct = default)
    {
        using var req = Auth(HttpMethod.Post, "/api/cloud/expiry-push/qr");
        return await SendAsync(req, CloudApiJsonContext.Default.ExpiryPushQrDto, ct) ?? new ExpiryPushQrDto();
    }

    /// <summary>开启/关闭提醒；未绑定时返回 null。</summary>
    public async Task<ExpiryPushStatusDto?> ExpiryPushEnabledAsync(bool enabled, CancellationToken ct = default)
    {
        var json = new JsonObject { ["enabled"] = enabled }.ToJsonString();
        using var req = Auth(HttpMethod.Post, "/api/cloud/expiry-push/enabled");
        req.Content = new StringContent(json, Encoding.UTF8, "application/json");
        return await SendAsync(req, CloudApiJsonContext.Default.ExpiryPushStatusDto, ct);
    }

    /// <summary>解除微信绑定。</summary>
    public async Task<ExpiryPushStatusDto?> ExpiryPushUnbindAsync(CancellationToken ct = default)
    {
        using var req = Auth(HttpMethod.Post, "/api/cloud/expiry-push/unbind");
        return await SendAsync(req, CloudApiJsonContext.Default.ExpiryPushStatusDto, ct);
    }

    /// <summary>发一条测试推送，验证绑定是否可用。</summary>
    public async Task<CloudActionResultDto> ExpiryPushTestAsync(CancellationToken ct = default)
    {
        using var req = Auth(HttpMethod.Post, "/api/cloud/expiry-push/test");
        return await SendAsync(req, CloudApiJsonContext.Default.CloudActionResultDto, ct) ?? new CloudActionResultDto();
    }

    public async Task ReportLoginAsync(string game, string uid = "", CancellationToken ct = default)
    {
        var obj = new JsonObject { ["game"] = game };
        if (!string.IsNullOrWhiteSpace(uid))
        {
            obj["uid"] = uid;
        }
        var json = obj.ToJsonString();
        using var req = Auth(HttpMethod.Post, "/api/cloud/report_login");
        req.Content = new StringContent(json, Encoding.UTF8, "application/json");
        try
        {
            await HttpClient.SendAsync(req, ct);
        }
        catch
        {
            // 上报失败不影响上号
        }
    }

    /// <summary>开始游戏 / 心跳：每 60 秒一次，服务端 90 秒收不到就认为已退出。</summary>
    public async Task ReportPlayAsync(string game, string uid = "", CancellationToken ct = default)
    {
        var obj = new JsonObject { ["game"] = game };
        if (!string.IsNullOrWhiteSpace(uid))
        {
            obj["uid"] = uid;
        }

        using var req = Auth(HttpMethod.Post, "/api/cloud/report_play");
        req.Content = new StringContent(obj.ToJsonString(), Encoding.UTF8, "application/json");
        try
        {
            // 心跳单独限时：网络卡住时别把下一次上报也一起拖过 90 秒有效期
            using var timeout = CancellationTokenSource.CreateLinkedTokenSource(ct);
            timeout.CancelAfter(TimeSpan.FromSeconds(10));
            await HttpClient.SendAsync(req, timeout.Token);
        }
        catch
        {
            // 心跳失败不影响游戏
        }
    }

    /// <summary>退出游戏：立刻让聊天室把「在玩 xx」变回「在线」。</summary>
    public async Task ReportStopAsync(string game, CancellationToken ct = default)
    {
        var json = new JsonObject { ["game"] = game }.ToJsonString();
        using var req = Auth(HttpMethod.Post, "/api/cloud/report_stop");
        req.Content = new StringContent(json, Encoding.UTF8, "application/json");
        try
        {
            await HttpClient.SendAsync(req, ct);
        }
        catch
        {
        }
    }

    /// <summary>Steam 进程心跳：运行中每 60 秒一次，退出时 running=false。</summary>
    public async Task ReportSteamAsync(bool running, CancellationToken ct = default)
    {
        var json = new JsonObject { ["running"] = running }.ToJsonString();
        using var req = Auth(HttpMethod.Post, "/api/cloud/report_steam");
        req.Content = new StringContent(json, Encoding.UTF8, "application/json");
        try
        {
            await HttpClient.SendAsync(req, ct);
        }
        catch
        {
        }
    }

    /// <summary>
    /// 查询本地引擎里是否还有该游戏的上号浏览器；引擎不可达返回 null（不据此判定退出）。
    /// </summary>
    public async Task<bool?> EngineStatusAsync(string game, CancellationToken ct = default)
    {
        try
        {
            using var resp = await HttpClient.GetAsync(
                SessionState.EngineUrl.TrimEnd('/') + "/engine/status", ct);
            if (!resp.IsSuccessStatusCode)
            {
                return null;
            }

            var body = await resp.Content.ReadAsStringAsync(ct);
            using var doc = JsonDocument.Parse(body);
            if (!doc.RootElement.TryGetProperty("alive", out var alive)
                || alive.ValueKind != JsonValueKind.Object)
            {
                return null;
            }

            return alive.TryGetProperty(game, out var v) && v.ValueKind == JsonValueKind.True;
        }
        catch
        {
            return null;
        }
    }

    // ---------------- 本地引擎（Selenium 服务） ----------------
    /// <param name="url">自定义游戏的打开地址；内置游戏传 null 由引擎查表。</param>
    public async Task<(bool ok, string body, string? error)> EngineOpenAsync(
        string game, string browser, string? url = null, string? name = null,
        string? driverPath = null, CancellationToken ct = default)
    {
        var body = WithTarget(
            new JsonObject { ["game"] = game, ["browser"] = browser }, url, name);
        if (!string.IsNullOrWhiteSpace(driverPath))
        {
            body["driver_path"] = driverPath;
        }

        return await EnginePostAsync("/engine/browser/open", body, ct);
    }

    public async Task<(bool ok, string body, string? error)> EngineCaptureAsync(
        string game, string? url = null, string? name = null, CancellationToken ct = default)
        => await EnginePostAsync("/engine/capture", WithTarget(new JsonObject { ["game"] = game }, url, name), ct);

    public async Task<(bool ok, string body, string? error)> EngineLoginAsync(
        string game, string browser, JsonElement cookies, string comboToken,
        string? url = null, string? name = null, string? driverPath = null,
        bool preferProfile = false, CancellationToken ct = default)
    {
        var body = WithTarget(new JsonObject
        {
            ["game"] = game,
            ["browser"] = browser,
            ["combo_token"] = comboToken,
            ["cookies"] = JsonNode.Parse(cookies.GetRawText()),
            // 自己的账号优先复用持久 profile（免扫码 + 自动续期）；共享账号仍强制注入。
            ["prefer_profile"] = preferProfile
        }, url, name);

        // 客户端已经准备好的驱动路径：让引擎跳过 Selenium Manager 的联网解析。
        if (!string.IsNullOrWhiteSpace(driverPath))
        {
            body["driver_path"] = driverPath;
        }

        return await EnginePostAsync("/engine/login", body, ct);
    }

    /// <summary>打开抖音登录页并返回二维码（data:/https:），用于客户端直接显示扫码。</summary>
    public async Task<(bool ok, string body, string? error)> EngineQrAsync(
        string game, string browser, string? url = null, string? name = null,
        CancellationToken ct = default)
        => await EnginePostAsync("/engine/qr",
            WithTarget(new JsonObject { ["game"] = game, ["browser"] = browser }, url, name), ct);

    /// <summary>轮询扫码登录结果（抖音登录成功会写入 sessionid）。</summary>
    public async Task<(bool ok, string body, string? error)> EngineQrStatusAsync(
        string game, string browser, string? url = null, string? name = null,
        CancellationToken ct = default)
        => await EnginePostAsync("/engine/qr/status",
            WithTarget(new JsonObject { ["game"] = game, ["browser"] = browser }, url, name), ct);

    /// <summary>
    /// 用本地固定登录 profile 检测登录态并取最新 Cookie（不注入、不清理）。
    /// cookies 传入服务端已保存的账号 Cookie，用于确认 profile 里是不是同一个账号。
    /// </summary>
    public async Task<(bool ok, string body, string? error)> EngineCookiesAsync(
        string game, string browser, JsonElement? cookies = null,
        string? url = null, string? name = null, CancellationToken ct = default)
    {
        var body = WithTarget(new JsonObject
        {
            ["game"] = game,
            ["browser"] = browser
        }, url, name);
        if (cookies is { ValueKind: JsonValueKind.Array } expected)
        {
            body["cookies"] = JsonNode.Parse(expected.GetRawText());
        }

        return await EnginePostAsync("/engine/cookies", body, ct);
    }

    /// <summary>
    /// 用本地固定登录 profile 检测登录态并取最新 Cookie（不注入、不清理）。
    /// cookies 传入服务端已保存的账号 Cookie，用于确认 profile 里是不是同一个账号。
    /// </summary>
    public async Task<(bool ok, string body, string? error)> EngineCookiesAsync(
        string game, string browser, JsonElement? cookies = null,
        string? url = null, string? name = null, CancellationToken ct = default)
    {
        var body = WithTarget(new JsonObject
        {
            ["game"] = game,
            ["browser"] = browser
        }, url, name);
        if (cookies is { ValueKind: JsonValueKind.Array } expected)
        {
            body["cookies"] = JsonNode.Parse(expected.GetRawText());
        }

        return await EnginePostAsync("/engine/cookies", body, ct);
    }

    /// <summary>
    /// 自定义游戏才带 url；name 用来让引擎的提示文案显示「抖音」而不是 custom_xxxxxxxx。
    /// 内置游戏两者都不传，引擎查表更可靠。
    /// </summary>
    private static JsonObject WithTarget(JsonObject body, string? url, string? name)
    {
        if (!string.IsNullOrWhiteSpace(url))
        {
            body["url"] = url;
        }

        if (!string.IsNullOrWhiteSpace(name))
        {
            body["name"] = name;
        }

        return body;
    }

    private static async Task<(bool ok, string body, string? error)> EnginePostAsync(string path, JsonObject payload, CancellationToken ct)
    {
        try
        {
            using var content = new StringContent(payload.ToJsonString(), Encoding.UTF8, "application/json");
            using var resp = await HttpClient.PostAsync(SessionState.EngineUrl.TrimEnd('/') + path, content, ct);
            var body = await resp.Content.ReadAsStringAsync(ct);
            return (resp.IsSuccessStatusCode, body, resp.IsSuccessStatusCode ? null : $"HTTP {(int)resp.StatusCode}");
        }
        catch (Exception ex)
        {
            return (false, string.Empty, ex.Message);
        }
    }
}