namespace QuickAnswer.Core.Ocr;

/// <summary>
/// OCR 引擎选择：优先 PP-OCRv5，模型缺失或初始化失败时回退到 Windows OCR。
/// </summary>
public static class OcrEngineFactory
{
    public static IOcrEngine Create(out string? fallbackReason)
    {
        var paddle = PaddleOcrEngine.TryCreate(out fallbackReason);
        if (paddle is not null)
            return paddle;

        return WinRtOcrEngine.Create();
    }

    public static IOcrEngine Create() => Create(out _);
}
