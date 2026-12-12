using System.Net;
using System.Net.Http.Headers;
using System.Net.Http.Json;
using System.Text.Json;
using QuickAnswer.Core.Models;

namespace QuickAnswer.Core.Api;

/// <summary>token 校验结果。</summary>
public enum TokenState
{
    /// <summary>有效。</summary>
    Valid,
    /// <summary>服务端明确拒绝（过期 / 被封）—— 该回登录页。</summary>
    Unauthorized,
    /// <summary>连不上服务端 —— 保留 token，别把用户踢下线。</summary>
    NetworkError,
}

public sealed class ApiException : Exception
{
    public HttpStatusCode Status { get; }
    public ApiException(HttpStatusCode status, string message) : base(message) => Status = status;
}

/// <summary>
/// 后端访问。BaseUrl 指向用户自己的 shenmi-server 网关，
/// 登录走它现有的 /api/auth/login，搜题走 /api/v2/qa/*。
///
/// 客户端不再上传原始 OCR、也不自己决定「答案算不算数」：
/// 课程权限、选项映射、答案核验状态全部由服务端返回。
/// </summary>
public sealed class ApiClient : IDisposable
{
    private static readonly JsonSerializerOptions JsonOpts = new(JsonSerializerDefaults.Web)
    {
        PropertyNameCaseInsensitive = true,
    };

    private readonly HttpClient _http;

    public string BaseUrl { get; private set; } = "";
    public string? AccessToken { get; private set; }
    public UserDto? CurrentUser { get; private set; }

    public ApiClient()
    {
        _http = new HttpClient(new HttpClientHandler
        {
            AutomaticDecompression = DecompressionMethods.All,
        })
        {
            Timeout = TimeSpan.FromSeconds(60),
        };
    }

    public void Configure(string baseUrl, string? token)
    {
        BaseUrl = (baseUrl ?? "").TrimEnd('/');
        AccessToken = token;
    }

    private HttpRequestMessage Request(HttpMethod method, string path)
    {
        var req = new HttpRequestMessage(method, BaseUrl + path);
        if (!string.IsNullOrEmpty(AccessToken))
            req.Headers.Authorization = new AuthenticationHeaderValue("Bearer", AccessToken);
        return req;
    }

    // ---------------------------------------------------------------- 认证

    public async Task<UserDto> LoginAsync(string username, string password, CancellationToken ct = default)
    {
        using var req = Request(HttpMethod.Post, "/api/auth/login");
        req.Content = JsonContent.Create(new { username, password }, options: JsonOpts);

        using var resp = await _http.SendAsync(req, ct).ConfigureAwait(false);
        var body = await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false);

        if (!resp.IsSuccessStatusCode)
            throw new ApiException(resp.StatusCode, ExtractDetail(body, resp.StatusCode));

        var login = JsonSerializer.Deserialize<LoginResponse>(body, JsonOpts)
                    ?? throw new ApiException(resp.StatusCode, "登录返回内容无法解析");

        if (string.IsNullOrEmpty(login.AccessToken) || login.User is null)
            throw new ApiException(resp.StatusCode, "登录返回缺少 token");

        AccessToken = login.AccessToken;
        CurrentUser = login.User;
        return login.User;
    }

    /// <summary>
    /// 启动时校验已保存的 token。
    /// 必须区分「token 失效」和「网连不上」：后者踢用户下线，等于断网就打不开软件。
    /// </summary>
    public async Task<(TokenState State, UserDto? User)> VerifyTokenAsync(CancellationToken ct = default)
    {
        if (string.IsNullOrEmpty(AccessToken))
            return (TokenState.Unauthorized, null);

        try
        {
            using var req = Request(HttpMethod.Get, "/api/auth/me");
            using var resp = await _http.SendAsync(req, ct).ConfigureAwait(false);

            if (resp.StatusCode is HttpStatusCode.Unauthorized or HttpStatusCode.Forbidden)
                return (TokenState.Unauthorized, null);

            if (!resp.IsSuccessStatusCode)
                return (TokenState.NetworkError, null);

            var body = await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false);
            using var doc = JsonDocument.Parse(body);
            if (doc.RootElement.TryGetProperty("user", out var u))
            {
                CurrentUser = JsonSerializer.Deserialize<UserDto>(u.GetRawText(), JsonOpts);
                return CurrentUser is null
                    ? (TokenState.NetworkError, null)
                    : (TokenState.Valid, CurrentUser);
            }

            return (TokenState.NetworkError, null);
        }
        catch
        {
            return (TokenState.NetworkError, null);
        }
    }

    // ---------------------------------------------------------------- 课程

    /// <summary>
    /// 拉当前账号可选的课程。返回 null 表示请求失败（路由不存在 / 服务端报错），
    /// 返回空列表表示接口通了但后台还没建课 —— 两种情况的提示完全不同。
    /// </summary>
    public async Task<List<CourseInfo>?> GetCoursesAsync(CancellationToken ct = default)
    {
        try
        {
            using var req = Request(HttpMethod.Get, "/api/v2/qa/courses");
            using var resp = await _http.SendAsync(req, ct).ConfigureAwait(false);
            if (!resp.IsSuccessStatusCode)
                return null;

            var body = await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false);
            var dto = JsonSerializer.Deserialize<CourseListResponse>(body, JsonOpts);
            return dto?.Items;
        }
        catch
        {
            return null;
        }
    }

    // ---------------------------------------------------------------- 检索 / 答卷

    /// <summary>
    /// 统一入口：服务端先查已核验题、再查同指纹待核验答案，都没有才调模型。
    /// 返回的 state 决定客户端怎么展示，不再用「相似度够不够」自己猜。
    /// </summary>
    public async Task<ResolveResponse> ResolveAsync(ResolveRequest request, CancellationToken ct = default)
    {
        using var req = Request(HttpMethod.Post, "/api/v2/qa/resolve");
        req.Content = JsonContent.Create(request, options: JsonOpts);

        using var resp = await _http.SendAsync(req, ct).ConfigureAwait(false);
        var body = await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false);

        if (!resp.IsSuccessStatusCode)
            throw new ApiException(resp.StatusCode, ExtractDetail(body, resp.StatusCode));

        var dto = JsonSerializer.Deserialize<ResolveResponse>(body, JsonOpts);
        if (dto is null || string.IsNullOrWhiteSpace(dto.State))
            throw new ApiException(resp.StatusCode, "检索返回内容无法解析");

        return dto;
    }

    /// <summary>
    /// 视觉模式只做「结构化转录」：模型把图里的题干和选项抄出来，不作答。
    /// 客户端拿到后再走同一条 ResolveAsync，答案仍然来自题库或统一编排。
    /// </summary>
    public async Task<TranscribeResponse> TranscribeAsync(
        string courseId, string dataUrl, CancellationToken ct = default)
    {
        using var req = Request(HttpMethod.Post, "/api/v2/qa/transcribe");
        req.Content = JsonContent.Create(new
        {
            course_id = courseId,
            image = dataUrl,
        }, options: JsonOpts);

        using var resp = await _http.SendAsync(req, ct).ConfigureAwait(false);
        var body = await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false);

        if (!resp.IsSuccessStatusCode)
            throw new ApiException(resp.StatusCode, ExtractDetail(body, resp.StatusCode));

        var dto = JsonSerializer.Deserialize<TranscribeResponse>(body, JsonOpts);
        if (dto is null || string.IsNullOrWhiteSpace(dto.State))
            throw new ApiException(resp.StatusCode, "转录返回内容无法解析");

        return dto;
    }

    /// <summary>反馈答案有误。失败不阻塞用户，返回原因供状态栏提示。</summary>
    public async Task<(bool Ok, string Message)> SendFeedbackAsync(
        FeedbackRequest request, CancellationToken ct = default)
    {
        try
        {
            using var req = Request(HttpMethod.Post, "/api/v2/qa/feedback");
            req.Content = JsonContent.Create(request, options: JsonOpts);

            using var resp = await _http.SendAsync(req, ct).ConfigureAwait(false);
            var body = await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false);

            if (!resp.IsSuccessStatusCode)
                return (false, ExtractDetail(body, resp.StatusCode));

            using var doc = JsonDocument.Parse(body);
            if (doc.RootElement.TryGetProperty("ok", out var ok) && ok.ValueKind == JsonValueKind.True)
                return (true, "");

            var detail = doc.RootElement.TryGetProperty("detail", out var d)
                ? d.GetString() ?? "反馈失败"
                : "反馈失败";
            return (false, detail);
        }
        catch (Exception ex)
        {
            return (false, ex.Message);
        }
    }

    public static string TypeName(QuestionType t) => t switch
    {
        QuestionType.Choice => "choice",
        QuestionType.Multi => "multi",
        QuestionType.Judge => "judge",
        QuestionType.Fill => "fill",
        QuestionType.Short => "short",
        _ => "choice",
    };

    private static string ExtractDetail(string body, HttpStatusCode status)
    {
        try
        {
            var err = JsonSerializer.Deserialize<ErrorDto>(body, JsonOpts);
            if (!string.IsNullOrWhiteSpace(err?.Detail))
                return err!.Detail!;
        }
        catch
        {
        }

        // 500 一律把服务端返回的原文带出来 —— 否则只有一个状态码，
        // 根本分不清是「后端没装题库模块」「AI 没配」还是「代码报错」。
        var snippet = (body ?? "").Trim();
        if (snippet.Length > 220)
            snippet = snippet[..220];

        return status switch
        {
            HttpStatusCode.Unauthorized => "未登录或登录已过期",
            HttpStatusCode.Forbidden => "账号已被禁用",
            HttpStatusCode.NotFound => "接口不存在——后端可能还没装 V2 题库模块，或服务器地址少了路径",
            _ => snippet.Length > 0
                ? $"服务端错误 HTTP {(int)status}：{snippet}"
                : $"请求失败（HTTP {(int)status}）",
        };
    }

    public void Dispose() => _http.Dispose();
}
