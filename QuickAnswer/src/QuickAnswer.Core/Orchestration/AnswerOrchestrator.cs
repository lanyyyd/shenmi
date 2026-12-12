using System.Diagnostics;
using QuickAnswer.Core.Api;
using QuickAnswer.Core.Models;
using QuickAnswer.Core.Storage;

namespace QuickAnswer.Core.Orchestration;

/// <summary>
/// 把 OCR 结果变成一条可展示的答案。
///
/// V2 起，判题、映射和核验都收归服务端：
///   客户端只负责「这一帧是不是一道完整题」和「服务端结果对应到本屏哪个选项」。
/// 这样换序、否定词、跨课程、待核验复用只有一套实现，不会客户端和服务端各错一半。
/// </summary>
public sealed class AnswerOrchestrator
{
    private readonly ApiClient _api;
    private readonly AppConfig _config;

    public AnswerOrchestrator(ApiClient api, AppConfig config)
    {
        _api = api;
        _config = config;
    }

    public Action<string>? StatusChanged { get; set; }

    /// <summary>返回 null 表示这一帧不值得处理（没识别到题目之类）。</summary>
    public async Task<AnswerResult?> ProcessAsync(
        ParsedQuestion q, string courseId, string captureId, string requestId,
        CancellationToken ct)
    {
        if (q.Options.Count == 0 && string.IsNullOrWhiteSpace(q.Stem))
            return null;

        if (q.Stem.Length < 6 && q.Options.Count == 0)
            return null;

        if (string.IsNullOrWhiteSpace(courseId))
            return Fail("请先选择课程", "needs_review");

        if (!q.IsComplete)
            return Fail(q.IncompleteReason.Length > 0 ? q.IncompleteReason : "题目不完整，请重新框选",
                "needs_review");

        var sw = Stopwatch.StartNew();
        StatusChanged?.Invoke("检索中…");

        var request = new ResolveRequest
        {
            CourseId = courseId,
            RequestId = requestId,
            CaptureId = captureId,
            Type = ApiClient.TypeName(q.Type),
            Stem = q.Stem,
            Options = q.Options
                .Select(o => new ResolveOption { Label = o.Key, Text = o.Text })
                .ToList(),
        };

        ResolveResponse response;
        try
        {
            response = await _api.ResolveAsync(request, ct).ConfigureAwait(false);
        }
        catch (OperationCanceledException)
        {
            throw;
        }
        catch (ApiException ex)
        {
            return Fail(ex.Message, "unavailable", sw);
        }
        catch (Exception ex)
        {
            return Fail("网络异常：" + ex.Message, "unavailable", sw);
        }

        if (ct.IsCancellationRequested)
            throw new OperationCanceledException(ct);

        var result = Build(q, response, sw);
        if (result.State is "verified_hit" or "pending_hit" or "ai_answer")
        {
            _config.TodayCount++;
            if (result.State == "verified_hit")
                _config.TodayHit++;
        }

        return result;
    }

    /// <summary>
    /// 视觉模式：模型只做结构化转录，拿到题干/选项后回到同一条检索链路。
    ///
    /// 不再让多模态模型「看着图直接给答案」——那条路既查不到题库，也无法做选项映射，
    /// 模型说什么用户就只能信什么。
    /// </summary>
    public async Task<AnswerResult> ProcessImageAsync(
        string dataUrl, string courseId, string captureId, string requestId,
        CancellationToken ct)
    {
        if (string.IsNullOrWhiteSpace(courseId))
            return Fail("请先选择课程", "needs_review");

        var sw = Stopwatch.StartNew();
        StatusChanged?.Invoke("AI 转录题目…");

        TranscribeResponse tr;
        try
        {
            tr = await _api.TranscribeAsync(courseId, dataUrl, ct).ConfigureAwait(false);
        }
        catch (OperationCanceledException)
        {
            throw;
        }
        catch (ApiException ex)
        {
            return Fail(DescribeVisionError(ex), "unavailable", sw);
        }
        catch (Exception ex)
        {
            return Fail("识图失败：" + ex.Message, "unavailable", sw);
        }

        if (tr.State != "transcribed")
        {
            var state = tr.State == "unavailable" ? "unavailable" : "needs_review";
            return Fail(tr.Detail ?? "没有从图中读到完整题目", state, sw);
        }

        var question = new ParsedQuestion
        {
            Type = ParseType(tr.Type),
            Stem = tr.Stem ?? "",
            IsComplete = true,
            Options = tr.Options
                .Select(o => new OptionItem { Key = o.Label, Text = o.Text })
                .ToList(),
        };

        if (question.Stem.Length == 0 && question.Options.Count == 0)
            return Fail("没有从图中读到完整题目", "needs_review", sw);

        var result = await ProcessAsync(question, courseId, captureId, requestId, ct)
            .ConfigureAwait(false);

        return result ?? Fail("转录结果为空", "needs_review", sw);
    }

    /// <summary>
    /// 404 / 405 基本只有一个原因：服务端还是老版本，没有 V2 转录接口。
    /// 直接说清楚要做什么，比让用户对着「请求失败」发呆强。
    /// </summary>
    private static string DescribeVisionError(Exception ex)
    {
        if (ex is ApiException api)
        {
            if (api.Status is System.Net.HttpStatusCode.NotFound or System.Net.HttpStatusCode.MethodNotAllowed)
                return "服务端还没有 V2 转录接口，先把 server/install.py 重跑一次";

            return api.Message;
        }

        return ex.Message;
    }

    private static QuestionType ParseType(string? type) => (type ?? "").ToLowerInvariant() switch
    {
        "choice" => QuestionType.Choice,
        "multi" => QuestionType.Multi,
        "judge" => QuestionType.Judge,
        "fill" => QuestionType.Fill,
        "short" => QuestionType.Short,
        _ => QuestionType.Unknown,
    };

    /// <summary>把服务端返回的 state 翻译成用户能看懂的一条答案。</summary>
    private static AnswerResult Build(ParsedQuestion q, ResolveResponse response, Stopwatch sw)
    {
        var labels = response.ScreenLabels ?? new List<string>();
        var texts = response.AnswerTexts ?? new List<string>();
        var targets = ResolveTargets(q, labels);

        if (q.Options.Count > 0 && targets.Count != labels.Count)
        {
            return new AnswerResult
            {
                Type = q.Type,
                State = "unavailable",
                Source = "",
                Detail = "答案与当前选项不匹配，请重新识别",
                ElapsedMs = sw.ElapsedMilliseconds,
            };
        }

        var result = new AnswerResult
        {
            Type = q.Type,
            Letter = string.Join(",", labels),
            Text = string.Join("、", texts),
            State = response.State,
            ReviewStatus = response.ReviewStatus ?? "",
            SaveStatus = response.SaveStatus ?? "",
            QuestionId = response.QuestionId,
            RevisionId = response.RevisionId,
            TargetOptions = targets,
            ElapsedMs = sw.ElapsedMilliseconds,
            Confidence = response.Confidence,
        };

        switch (response.State)
        {
            case "verified_hit":
                result.Source = "题库";
                result.Detail = $"题库已核验 · {response.Score:P0} · {sw.ElapsedMilliseconds}ms";
                result.LowConfidence = false;
                break;

            case "pending_hit":
                result.Source = "题库·待核验";
                result.Detail = "AI 参考 · 待核验，仅供参考";
                result.LowConfidence = true;
                break;

            case "ai_answer":
                result.Source = "AI";
                result.Detail = response.SaveStatus == "not_saved"
                    ? "AI 作答 · 本次未保存，稍后自动补写"
                    : "AI 作答 · 已写入待核验";
                result.LowConfidence = true;
                break;

            case "needs_review":
                result.Source = "";
                result.Detail = response.Detail ?? "题目不完整，请重新框选";
                break;

            default:
                result.Source = "";
                result.State = "unavailable";
                result.Detail = response.Detail ?? "检索服务不可用";
                break;
        }

        return result;
    }

    private static List<OptionItem> ResolveTargets(ParsedQuestion q, List<string> labels)
    {
        var list = new List<OptionItem>();
        foreach (var label in labels)
        {
            var option = q.Options.FirstOrDefault(
                o => o.Key.Equals(label, StringComparison.OrdinalIgnoreCase));
            if (option is null)
                return new List<OptionItem>();

            list.Add(option);
        }

        return list;
    }

    private AnswerResult Fail(string reason, string state, Stopwatch? sw = null)
    {
        var result = AnswerResult.Fail(reason, state);
        result.ElapsedMs = sw?.ElapsedMilliseconds ?? 0;
        return result;
    }
}
