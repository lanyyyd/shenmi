using System.Text.RegularExpressions;
using QuickAnswer.Core.Models;

namespace QuickAnswer.Core.Match;

/// <summary>
/// 以「答案内容」为准定位本地选项字母。
///
/// 题库和 AI 的字母都可能是错的（选项顺序、模型口误、服务端映射偏差），
/// 但答案文本通常是准的。这里先拿答案文本去和本地选项逐一比对，
/// 命中就使用本地选项自己的字母，匹配不上才退回原字母。
/// </summary>
public static class AnswerTextResolver
{
    public sealed record Resolved(string Letter, List<OptionItem> Options, bool FromContent);

    private static readonly Regex AnswerPrefix = new(
        @"^\s*(?:正确答案|答案|答|选项)\s*[:：]?\s*", RegexOptions.Compiled);

    private static readonly Regex OptionLabel = new(
        @"^\s*[A-Ha-h]\s*[\.、．,，:：)）]\s*", RegexOptions.Compiled);

    private static readonly Regex LetterOnly = new(
        @"^[A-Ha-h](?:\s*[,，、;/]\s*[A-Ha-h])*$", RegexOptions.Compiled);

    private static readonly Regex PartSplit = new(
        @"[、,，;；/|\r\n]+", RegexOptions.Compiled);

    public static Resolved Resolve(ParsedQuestion q, string? answerText, string? fallbackLetter)
    {
        var fallback = NormalizeLetter(fallbackLetter, q.Options);
        if (q.Options.Count == 0)
            return new Resolved(fallback, new List<OptionItem>(), false);

        var cleaned = Clean(answerText);
        if (cleaned.Length == 0)
            return new Resolved(fallback, OptionsFor(q, fallback), false);

        // 答案文本本身就是字母（"A" / "A,C"）时，以它为准，而不是反过来信模型给的字母。
        if (LetterOnly.IsMatch(cleaned))
        {
            string fromText = NormalizeLetter(cleaned, q.Options);
            return fromText.Length > 0
                ? new Resolved(fromText, OptionsFor(q, fromText), true)
                : new Resolved(fallback, OptionsFor(q, fallback), false);
        }

        var parts = PartSplit.Split(cleaned)
            .Select(p => p.Trim())
            .Where(p => p.Length > 0)
            .ToArray();

        // 多选题优先按分隔符拆开，每段分别匹配；拆不开再退回整段。
        if (q.Type == QuestionType.Multi && parts.Length >= 2)
        {
            var multi = ResolveParts(q, parts);
            if (multi is not null)
                return multi;
        }

        // 先整段比对：单选题、或者答案文本本身就是完整选项时走这里。
        string single = BestKey(q.Options, cleaned);
        if (single.Length > 0)
            return ContentResult(q, new[] { single });

        // 多选答案常见「选项一、选项二」；逐段都匹配上才采用，避免把带逗号的
        // 单个选项拆坏后误判。
        if (parts.Length < 2)
            return new Resolved(fallback, OptionsFor(q, fallback), false);

        var resolvedParts = ResolveParts(q, parts);
        return resolvedParts ?? new Resolved(fallback, OptionsFor(q, fallback), false);
    }

    private static Resolved? ResolveParts(ParsedQuestion q, string[] parts)
    {
        var keys = new List<string>(parts.Length);
        foreach (var part in parts)
        {
            string key = BestKey(q.Options, part);
            if (key.Length == 0)
                return null;
            keys.Add(key);
        }

        return ContentResult(q, keys);
    }

    private static Resolved ContentResult(ParsedQuestion q, IEnumerable<string> keys)
    {
        var letter = string.Join(",", keys
            .Where(k => k.Length > 0)
            .Distinct(StringComparer.OrdinalIgnoreCase));
        return new Resolved(letter, OptionsFor(q, letter), true);
    }

    private static string Clean(string? answerText)
    {
        if (string.IsNullOrWhiteSpace(answerText))
            return "";

        string text = answerText.Trim();
        text = AnswerPrefix.Replace(text, "");
        text = OptionLabel.Replace(text, "");
        return text.Trim().Trim('。', '.', '；', ';', '！', '!', ' ', '\t');
    }

    /// <summary>返回最可信的本地选项字母；分数不够或两个选项咬得太近时返回空串。</summary>
    private static string BestKey(IReadOnlyList<OptionItem> options, string answer)
    {
        string norm = OptionMapper.NormalizeOptionText(answer);
        if (norm.Length == 0)
            return "";

        var scored = new List<(string Key, double Score)>(options.Count);
        foreach (var option in options)
        {
            string optionNorm = OptionMapper.NormalizeOptionText(option.Text, option.Key);
            double score = Score(norm, optionNorm);
            scored.Add((option.Key, score));
        }
        scored.Sort((a, b) => b.Score.CompareTo(a.Score));

        double best = scored[0].Score;
        double second = scored.Count > 1 ? scored[1].Score : 0.0;

        if (best >= 0.85)
            return scored[0].Key;
        if (best >= 0.62 && best - second >= 0.12)
            return scored[0].Key;
        return "";
    }

    private static double Score(string answerNorm, string optionNorm)
    {
        if (answerNorm.Length == 0 || optionNorm.Length == 0)
            return 0;
        if (answerNorm == optionNorm)
            return 1.0;

        // 长选项常被 AI 连同一小段解释一起返回；包含关系已经足够可信。
        if (optionNorm.Length >= 3
            && (answerNorm.Contains(optionNorm, StringComparison.Ordinal)
                || optionNorm.Contains(answerNorm, StringComparison.Ordinal)))
            return 0.95;

        return OptionMapper.ScoreOption(answerNorm, optionNorm);
    }

    private static string NormalizeLetter(string? letter, IReadOnlyList<OptionItem> options)
    {
        var keys = OptionMapper.SplitKeys(letter);
        if (options.Count == 0)
            return string.Join(",", keys.Distinct(StringComparer.OrdinalIgnoreCase));

        var valid = keys
            .Where(k => options.Any(o => o.Key.Equals(k, StringComparison.OrdinalIgnoreCase)))
            .ToArray();
        return string.Join(",", valid.Distinct(StringComparer.OrdinalIgnoreCase));
    }

    private static List<OptionItem> OptionsFor(ParsedQuestion q, string letter)
    {
        var keys = OptionMapper.SplitKeys(letter);
        if (keys.Length == 0)
            return new List<OptionItem>();

        return q.Options
            .Where(o => keys.Any(k => k.Equals(o.Key, StringComparison.OrdinalIgnoreCase)))
            .ToList();
    }
}
