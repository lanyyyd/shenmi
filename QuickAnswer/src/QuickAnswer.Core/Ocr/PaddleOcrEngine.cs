using System.Runtime.InteropServices;
using QuickAnswer.Core.Capture;
using QuickAnswer.Core.Models;
using QuickAnswer.Core.Parse;
using RapidOcrNet;
using SkiaSharp;

namespace QuickAnswer.Core.Ocr;

/// <summary>
/// PP-OCRv5（中文）ONNX 引擎。检测 + 逐行识别都在原图上做，
/// 不经过为 Windows OCR 准备的灰度/反相/锐化流程。
///
/// 模型文件：
///   models/v5/*.onnx   由 RapidOcrNet 包复制（检测 + 方向分类）
///   models/ocr/*.onnx  仓库内置的 PP-OCRv5 中文识别模型和字典
/// 模型缺失时 TryCreate 返回 null，由调用方回退到 Windows OCR。
/// </summary>
public sealed class PaddleOcrEngine : IOcrEngine, IDisposable
{
    private static readonly RapidOcrOptions Options = RapidOcrOptions.PythonCompat with
    {
        // 屏幕截图的短边通常不大，960 比 736 更能保住小字；再大只是变慢。
        LimitSideLen = 960,
        Padding = 12,
        // 题干一定是正向的，跳过 180° 分类，省一次模型推理。
        DoAngle = false,
        TextScore = 0.45f,
        ReturnWordBox = false,
    };

    private readonly RapidOcr _ocr = new();
    private readonly SemaphoreSlim _gate = new(1, 1);
    private bool _disposed;

    public string Name => "PaddleOCR PP-OCRv5";
    public bool IsAvailable => !_disposed;
    public string? UnavailableReason => null;
    public bool UsesRawImage => true;

    private PaddleOcrEngine()
    {
    }

    /// <summary>模型和推理环境都就绪时返回实例，否则返回 null 并给出原因。</summary>
    public static PaddleOcrEngine? TryCreate(out string? unavailableReason)
    {
        string baseDir = AppContext.BaseDirectory;
        string det = Path.Combine(baseDir, "models", "v5", "ch_PP-OCRv5_mobile_det.onnx");
        string cls = Path.Combine(baseDir, "models", "v5", "ch_PP-LCNet_x0_25_textline_ori_cls_mobile.onnx");
        string rec = Path.Combine(baseDir, "models", "ocr", "ch_PP-OCRv5_rec_mobile.onnx");
        string keys = Path.Combine(baseDir, "models", "ocr", "ppocrv5_dict.txt");

        foreach (var path in new[] { det, cls, rec, keys })
        {
            if (!File.Exists(path))
            {
                unavailableReason = "缺少 PP-OCRv5 模型：" + path;
                return null;
            }
        }

        try
        {
            var engine = new PaddleOcrEngine();
            engine._ocr.InitModels(det, cls, rec, keys);
            engine.WarmupInBackground();
            unavailableReason = null;
            return engine;
        }
        catch (Exception ex)
        {
            unavailableReason = "PP-OCRv5 初始化失败：" + ex.Message;
            return null;
        }
    }

    public async Task<List<OcrTextLine>> RecognizeAsync(CapturedImage image)
    {
        var result = new List<OcrTextLine>();
        if (_disposed || image.Width <= 0 || image.Height <= 0)
            return result;

        int bytes = image.Width * image.Height * 4;
        if (image.Bgra.Length < bytes)
            return result;

        await _gate.WaitAsync().ConfigureAwait(false);
        try
        {
            var info = new SKImageInfo(image.Width, image.Height,
                SKColorType.Bgra8888, SKAlphaType.Opaque);
            using var bitmap = new SKBitmap(info);
            IntPtr pixels = bitmap.GetPixels();
            if (pixels == IntPtr.Zero)
                return result;

            Marshal.Copy(image.Bgra, 0, pixels, bytes);

            var ocr = await Task.Run(() => _ocr.Detect(bitmap, Options)).ConfigureAwait(false);
            if (ocr?.TextBlocks is null)
                return result;

            double scale = image.Scale > 0 ? image.Scale : 1;
            var origin = image.SourceRect;

            foreach (var block in ocr.TextBlocks)
            {
                string text = block.Text?.Trim() ?? "";
                if (text.Length == 0)
                    continue;

                var points = block.BoxPoints;
                if (points is null || points.Length == 0)
                    continue;

                int minX = int.MaxValue, minY = int.MaxValue;
                int maxX = int.MinValue, maxY = int.MinValue;
                foreach (var point in points)
                {
                    minX = Math.Min(minX, point.X);
                    minY = Math.Min(minY, point.Y);
                    maxX = Math.Max(maxX, point.X);
                    maxY = Math.Max(maxY, point.Y);
                }

                var rect = new ScreenRect(
                    origin.X + (int)Math.Round(minX / scale),
                    origin.Y + (int)Math.Round(minY / scale),
                    Math.Max(1, (int)Math.Round((maxX - minX) / scale)),
                    Math.Max(1, (int)Math.Round((maxY - minY) / scale)));

                double confidence = -1;
                if (block.CharScores is { Length: > 0 })
                    confidence = block.CharScores.Average(score => (double)score);
                else if (block.BoxScore > 0)
                    confidence = block.BoxScore;

                result.Add(new OcrTextLine(text, rect, confidence));
            }

            result.Sort((a, b) =>
            {
                int byY = a.Rect.Y.CompareTo(b.Rect.Y);
                return byY != 0 ? byY : a.Rect.X.CompareTo(b.Rect.X);
            });
        }
        catch
        {
            // 单帧识别失败返回已拿到的部分，不打断监听循环。
        }
        finally
        {
            _gate.Release();
        }

        return result;
    }

    /// <summary>后台跑一次推理，避免第一帧把 ONNX 会话初始化时间算进用户等待。</summary>
    private void WarmupInBackground()
    {
        _ = Task.Run(() =>
        {
            try
            {
                _gate.Wait();
                try
                {
                    using var bitmap = new SKBitmap(new SKImageInfo(96, 32,
                        SKColorType.Bgra8888, SKAlphaType.Opaque));
                    bitmap.Erase(SKColors.White);
                    _ocr.Detect(bitmap, Options);
                }
                finally
                {
                    _gate.Release();
                }
            }
            catch
            {
                // 预热失败不影响真正识别
            }
        });
    }

    public void Dispose()
    {
        if (_disposed)
            return;
        _disposed = true;
        try
        {
            _ocr.Dispose();
        }
        catch
        {
        }
        _gate.Dispose();
    }
}
