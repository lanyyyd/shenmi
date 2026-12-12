using System.Text;
using System.Text.RegularExpressions;
using QuickAnswer.Core.Match;
using QuickAnswer.Core.Models;

namespace QuickAnswer.Core.Parse;

/// <summary>
/// OCR 出来的一行文字 + 它在屏幕上的位置（物理像素）。
/// Confidence 小于 0 表示引擎没有返回置信度（Windows OCR）。
/// </summary>
public sealed record OcrTextLine(string Text, ScreenRect Rect, double Confidence = -1);

/// <summary>
/// 把 OCR 的散乱文本还原成「题干 + 选项 + 题型」。
///
/// 旧实现按 Y/X 全区排序、要求 A→B→C 连续、把选项之后的每一行都并入上一个选项，
/// 结果一行「下一题」会变成 D 的后半句、漏一个 B 时 C/D 也会被吞。
/// 现在改成按几何位置切块：
///   1. 同一行的多个片段先聚成一行（标签和正文分列时按同行配对）；
///   2. 从 A 开始找成组选项，字母必须严格连续；出现缺号立即停止并判「不完整」；
///   3. 选项区终点由下一题号、界面按钮、明显行距或左边界决定，终点之后的内容一律丢弃；
///   4. 先判完整性，再判题型；不完整就提示重框，不把残缺题送去问模型。
/// 原始 OCR 只保留在本地诊断文件里，不会上传。
/// </summary>
public static class QuestionParser
{
    // 允许：A. / A、/ A) / （A）/ 【A】/ A：
    private static readonly Regex LabelRx = new(
        @"^\s*[（(【\[]?\s*(?<k>[A-HＡ-Ｈ])\s*(?<r>[）)】\]]?)\s*(?<sep>[.．、,，:：]?)\s*(?<t>.*)$",
        RegexOptions.Compiled);

    // 下一题的题号：1. / 12、/ 第3题
    private static readonly Regex QuestionNoRx = new(
        @"^\s*(?:第\s*\d{1,3}\s*题|\d{1,3}\s*[.．、,，:：)）])\s*",
        RegexOptions.Compiled);

    private static readonly Regex MultiHintRx = new(
        @"多选|多项选择|不定项|选出所有|下列各项中.*的是|至少.*项",
        RegexOptions.Compiled);

    private static readonly Regex BlankRx = new(
        @"[（(]\s*[）)]|_{2,}|＿{2,}|\(\s*\)",
        RegexOptions.Compiled);

    private static readonly Regex InlineOptionRx = new(
        @"(?:^|\n)\s*[A-HＡ-Ｈ]\s*[.．、,，:：)）]",
        RegexOptions.Compiled);

    private static readonly HashSet<string> UiWords = new(StringComparer.Ordinal)
    {
        "提交", "提交答案", "下一题", "上一题", "返回", "确认", "取消",
        "交卷", "开始答题", "保存", "退出", "关闭", "重新答题", "查看解析",
    };

    public static ParsedQuestion Parse(IReadOnlyList<OcrTextLine> lines)
    {
        var q = new ParsedQuestion();
        if (lines.Count == 0)
        {
            q.IncompleteReason = "没有识别到文字";
            return q;
        }

        var valid = lines
            .Where(l => !string.IsNullOrWhiteSpace(l.Text) && !l.Rect.IsEmpty)
            .ToList();

        if (valid.Count == 0)
        {
            q.IncompleteReason = "没有识别到文字";
            return q;
        }

        q.RawOcr = string.Join("\n",
            valid.OrderBy(l => l.Rect.Y).ThenBy(l => l.Rect.X).Select(l => l.Text.Trim()));
        q.BlockRect = Union(valid.Select(l => l.Rect));

        int medianH = Median(valid.Select(l => l.Rect.Height).Where(h => h > 0).ToList());
        int tolerance = Math.Max(6, medianH / 2);

        var rows = BuildRows(valid, tolerance);
        if (rows.Count == 0)
        {
            q.IncompleteReason = "没有识别到完整文字行";
            return q;
        }

        // ---- 1. 找选项组起点：必须是 A ----
        int optionStart = -1;
        for (int start = 0; start < rows.Count; start++)
        {
            if (TryOption(rows[start], out var key, out var body, out bool marker)
                && key == "A" && (marker || body.Length > 0))
            {
                optionStart = start;
                break;
            }
        }

        if (optionStart < 0)
        {
            // 没有选项：可能是填空/简答，也可能是选项没框进来。
            q.Stem = CleanStem(string.Join("\n", rows.Select(r => r.Text.Trim())));
            q.StemRect = rows[0].Rect;
            q.Type = DetectType(q);

            if (string.IsNullOrWhiteSpace(q.Stem))
            {
                q.IncompleteReason = "未识别到题干";
            }
            else if (LooksLikeChoice(q.Stem, q.RawOcr))
            {
                q.IncompleteReason = "未识别到完整选项，请重新框选";
            }
            else
            {
                q.IsComplete = true;
            }

            return q;
        }

        // ---- 2. 题干 = 第一个选项之前的所有行 ----
        var stemRows = rows.Take(optionStart).ToList();
        q.Stem = CleanStem(string.Join("\n", stemRows.Select(r => r.Text.Trim())));
        q.StemRect = stemRows.Count > 0 ? stemRows[0].Rect : rows[optionStart].Rect;

        // ---- 3. 逐行读选项，遇到边界就停 ----
        var drafts = new List<OptionDraft>();
        string expected = "A";
        string incomplete = "";
        bool hasNextBlock = false;

        int optionX = rows[optionStart].X;
        int lastBottom = rows[optionStart].Bottom;
        int i = optionStart;

        for (; i < rows.Count; i++)
        {
            var row = rows[i];

            if (TryOption(row, out var key, out var body, out _, allowLoose: drafts.Count > 0))
            {
                if (key == expected)
                {
                    var draft = new OptionDraft(key, new StringBuilder(body), row.Rect, row.X, row.Bottom);
                    drafts.Add(draft);
                    expected = NextKey(expected);
                    lastBottom = row.Bottom;
                    continue;
                }

                // 字母跳号 / 重复 / 倒退：选项组到此为止，别硬把后面的内容塞进上一项。
                incomplete = $"选项字母不连续（缺少 {expected}）";
                hasNextBlock = key == "A";
                break;
            }

            // 折行：只有在行距正常、且没有退回到题干左侧时才并入上一个选项。
            bool continuation = drafts.Count > 0
                && !IsQuestionStart(row)
                && !IsUiRow(row)
                && row.Y - lastBottom <= Math.Max(12, (int)(medianH * 1.6))
                && row.X >= optionX - 10;

            if (continuation)
            {
                var last = drafts[^1];
                if (last.Text.Length > 0)
                    last.Text.Append(' ');
                last.Text.Append(row.Text.Trim());
                drafts[^1] = last with
                {
                    Rect = Union(new[] { last.Rect, row.Rect }),
                    Bottom = row.Bottom,
                };
                lastBottom = row.Bottom;
                continue;
            }

            // 边界：下一题 / 按钮 / 明显间距 / 退回左边界。
            hasNextBlock = IsQuestionStart(row) || (TryOption(row, out var k2, out _, out _) && k2 == "A");
            break;
        }

        // 选项组之后如果还有题号或另一个 A，说明框里不止一道题。
        if (!hasNextBlock)
        {
            for (int j = i + 1; j < rows.Count; j++)
            {
                if (IsQuestionStart(rows[j])
                    || (TryOption(rows[j], out var k, out _, out _) && k == "A"))
                {
                    hasNextBlock = true;
                    break;
                }
            }
        }

        // ---- 4. 组装选项（不做字母重排：屏幕上写的是 B，答案就该返回 B）----
        foreach (var draft in drafts)
        {
            q.Options.Add(new OptionItem
            {
                Key = draft.Key,
                Text = CleanOptionText(draft.Text.ToString()),
                Rect = draft.Rect,
            });
        }

        q.Type = DetectType(q);

        // ---- 5. 完整性 ----
        if (string.IsNullOrWhiteSpace(q.Stem))
        {
            q.IncompleteReason = "未识别到题干";
        }
        else if (q.Options.Count == 0)
        {
            q.IncompleteReason = "未识别到完整选项，请重新框选";
        }
        else if (q.Options.Any(o => o.Text.Length == 0))
        {
            q.IncompleteReason = "有选项内容为空，请重新框选";
        }
        else if (q.Type is QuestionType.Choice or QuestionType.Multi or QuestionType.Judge
                 && q.Options.Count < 2)
        {
            q.IncompleteReason = "选项不足两项，请重新框选";
        }
        else if (incomplete.Length > 0)
        {
            q.IncompleteReason = incomplete;
        }
        else if (hasNextBlock)
        {
            q.IncompleteReason = "检测到多道题，请缩小框选范围";
        }
        else if (UiWords.Contains(q.Stem.Split('\n').Last().Trim()))
        {
            q.IncompleteReason = "题干末尾疑似界面按钮，请重新框选";
        }
        else
        {
            q.IsComplete = true;
        }

        return q;
    }

    // ---------------------------------------------------------------- 行聚类

    private sealed class Row
    {
        public List<OcrTextLine> Lines { get; } = new();
        public int X { get; set; } = int.MaxValue;
        public int Right { get; set; }
        public int Y { get; set; } = int.MaxValue;
        public int Bottom { get; set; }
        public int Height => Math.Max(0, Bottom - Y);
        public int CenterY => Y + Height / 2;
        public ScreenRect Rect => new(X, Y, Math.Max(0, Right - X), Height);

        public string Text => string.Join(" ",
            Lines.OrderBy(l => l.Rect.X).Select(l => l.Text.Trim()).Where(s => s.Length > 0));

        public void Add(OcrTextLine line)
        {
            Lines.Add(line);
            X = Math.Min(X, line.Rect.X);
            Right = Math.Max(Right, line.Rect.Right);
            Y = Math.Min(Y, line.Rect.Y);
            Bottom = Math.Max(Bottom, line.Rect.Bottom);
        }
    }

    private static List<Row> BuildRows(List<OcrTextLine> lines, int tolerance)
    {
        var sorted = lines.OrderBy(l => l.Rect.Y).ThenBy(l => l.Rect.X).ToList();
        var rows = new List<Row>();
        Row? current = null;

        foreach (var line in sorted)
        {
            int center = line.Rect.CenterY;

            if (current is not null
                && Math.Abs(center - current.CenterY) <= tolerance
                && (line.Rect.X <= current.Right + tolerance || line.Rect.Y <= current.Bottom))
            {
                current.Add(line);
                continue;
            }

            current = new Row();
            current.Add(line);
            rows.Add(current);
        }

        return rows;
    }

    // ---------------------------------------------------------------- 选项识别

    private sealed record OptionDraft(
        string Key, StringBuilder Text, ScreenRect Rect, int X, int Bottom);

    private static bool TryOption(Row row, out string key, out string body, out bool hasMarker,
        bool allowLoose = false)
    {
        key = "";
        body = "";
        hasMarker = false;

        var parts = row.Lines.OrderBy(l => l.Rect.X).ToList();
        if (parts.Count == 0)
            return false;

        var first = parts[0].Text.Trim();
        var m = LabelRx.Match(first);
        if (!m.Success)
            return false;

        key = NormalizeKey(m.Groups["k"].Value);
        bool bracket = m.Groups["r"].Value.Length > 0;
        bool sep = m.Groups["sep"].Value.Length > 0;
        hasMarker = bracket || sep;
        body = m.Groups["t"].Value.Trim();

        // 标签与正文分列：A | 打印机
        if (body.Length == 0 && parts.Count > 1)
        {
            body = string.Join(" ", parts.Skip(1).Select(p => p.Text.Trim()));
            return body.Length > 0 || hasMarker;
        }

        // 只有标签，正文在下一行 —— 允许，后面按折行处理。
        if (body.Length == 0)
            return hasMarker || allowLoose;

        // 没有分隔符的「B 鼠标」只在已经进入选项组之后才认，
        // 否则题干里随便一句以字母开头的英文都会被当成选项。
        return hasMarker || key == "A" || allowLoose;
    }

    private static bool IsQuestionStart(Row row) => QuestionNoRx.IsMatch(row.Text);

    private static bool IsUiRow(Row row)
    {
        var text = row.Text.Trim();
        if (text.Length == 0 || text.Length > 16)
            return false;

        if (UiWords.Contains(text))
            return true;

        // 「上一题   提交」这类同一行并排的按钮，整行很短时也按按钮处理。
        return text.Length <= 10 && UiWords.Any(w => text.Contains(w, StringComparison.Ordinal));
    }

    // ---------------------------------------------------------------- 题型

    private static QuestionType DetectType(ParsedQuestion q)
    {
        if (q.Options.Count >= 2)
        {
            if (q.Options.Count == 2)
            {
                var a = TextNormalizer.Normalize(q.Options[0].Text);
                var b = TextNormalizer.Normalize(q.Options[1].Text);
                bool judgePair =
                    (a is "正确" or "对" or "是" or "t" or "true" && b is "错误" or "错" or "否" or "f" or "false")
                    || (b is "正确" or "对" or "是" or "t" or "true" && a is "错误" or "错" or "否" or "f" or "false");
                if (judgePair)
                    return QuestionType.Judge;
            }

            if (MultiHintRx.IsMatch(q.Stem) || q.Options.Count > 4)
                return QuestionType.Multi;

            return QuestionType.Choice;
        }

        if (Regex.IsMatch(q.Stem, @"判断|对错|是否正确|√|×"))
            return QuestionType.Judge;

        if (BlankRx.IsMatch(q.Stem))
            return QuestionType.Fill;

        return QuestionType.Short;
    }

    private static bool LooksLikeChoice(string stem, string rawOcr)
    {
        if (string.IsNullOrWhiteSpace(stem))
            return false;

        if (Regex.IsMatch(stem, @"下列|以下|单项选择|多项选择|不定项|选出|选项"))
            return true;

        // 题干里已经出现 A. / B、 这种选项痕迹，却一个都没切出来：
        // 说明框选或 OCR 有问题，不能降级成简答题去问模型。
        return InlineOptionRx.IsMatch(rawOcr);
    }

    // ---------------------------------------------------------------- 工具

    private static string CleanStem(string raw)
    {
        var s = raw.Replace("\r", "").Trim();
        return Regex.Replace(s, @"\n{2,}", "\n").Trim();
    }

    private static string CleanOptionText(string raw)
    {
        var s = Regex.Replace(raw.Replace("\r", ""), @"[ \t]+", " ").Trim();
        return Regex.Replace(s, @"\n{2,}", "\n").Trim();
    }

    private static string NormalizeKey(string k)
    {
        var c = char.ToUpperInvariant(k[0]);
        if (c >= 'Ａ' && c <= 'Ｈ')
            c = (char)('A' + (c - 'Ａ'));
        return c.ToString();
    }

    private static string NextKey(string key)
    {
        if (key.Length == 0) return "A";
        return ((char)(key[0] + 1)).ToString();
    }

    private static int Median(List<int> values)
    {
        if (values.Count == 0)
            return 0;

        values.Sort();
        return values[values.Count / 2];
    }

    private static ScreenRect Union(IEnumerable<ScreenRect> rects)
    {
        var list = rects.Where(r => !r.IsEmpty).ToList();
        if (list.Count == 0)
            return default;

        int x1 = list.Min(r => r.X);
        int y1 = list.Min(r => r.Y);
        int x2 = list.Max(r => r.Right);
        int y2 = list.Max(r => r.Bottom);
        return new ScreenRect(x1, y1, x2 - x1, y2 - y1);
    }
}
