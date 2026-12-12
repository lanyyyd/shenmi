using System.Diagnostics;
using System.Text;
using Microsoft.UI;
using Microsoft.UI.Windowing;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Controls.Primitives;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Imaging;
using QuickAnswer.App.Interop;
using QuickAnswer.App.Services;
using QuickAnswer.Core.Api;
using QuickAnswer.Core.Capture;
using QuickAnswer.Core.Detect;
using QuickAnswer.Core.Diagnostics;
using QuickAnswer.Core.Imaging;
using QuickAnswer.Core.Match;
using QuickAnswer.Core.Models;
using QuickAnswer.Core.Ocr;
using QuickAnswer.Core.Orchestration;
using QuickAnswer.Core.Parse;
using QuickAnswer.Core.Storage;
using Windows.Graphics.Imaging;
using Windows.Security.Cryptography;
using static QuickAnswer.App.Interop.NativeMethods;

namespace QuickAnswer.App.Views;

public sealed partial class MainWindow : Window
{
    private const int HotkeyRecognize = 1;
    private const int HotkeyLoop = 2;
    private const int HotkeyStealth = 3;
    private const int HotkeyPanic = 4;

    /// <summary>视觉模式下截图缩到这个最长边再发出去。再大模型自己也会缩，白花 token。</summary>
    private const int VisionMaxSide = 1600;

    private readonly IOcrEngine _ocr;
    private readonly OcrPipeline _pipeline;
    private readonly AnswerOrchestrator _orchestrator;

    private CancellationTokenSource? _loopCts;
    private SubclassProc? _wndProc;

    private OverlayWindow? _overlay;
    private StealthWindow? _stealth;

    private byte[]? _lastFrame;
    private string _lastFingerprint = "";
    private int _sameFrameTicks;
    private DateTime _lastTriggerUtc = DateTime.MinValue;
    private bool _working;
    private bool _ready;
    private bool _clearOnStale;

    private CancellationTokenSource? _requestCts;
    private string _currentCaptureId = "";
    private long _lastQuestionId;
    private long _lastRevisionId;
    private string _lastCourseId = "";

    public MainWindow()
    {
        InitializeComponent();

        Title = "QuickAnswer";
        ExtendsContentIntoTitleBar = true;
        SetTitleBar(TitleBarArea);

        WindowHelper.Resize(this, 420, 700);
        WindowHelper.CenterOnScreen(this, 420, 700);
        // 主窗口就是普通软件窗口：Alt+Tab 能看到、任务栏有图标。
        // 隐蔽只作用于悬浮窗和标注层，不该让用户找不到主程序。
        AppWindow.IsShownInSwitchers = true;

        _ocr = OcrEngineFactory.Create();
        _pipeline = new OcrPipeline(_ocr);
        OcrDiagnostics.Enabled = App.Config.SaveDiagnostics;
        _orchestrator = new AnswerOrchestrator(App.Api, App.Config)
        {
            // 状态同时推给浮层：换题之后、答案回来之前，卡片上要能看出程序在跑
            StatusChanged = s => Post(() =>
            {
                StatusLabel.Text = s;
                ShowProgressOnOverlay(s);
            }),
        };

        LoadConfigIntoUi();
        HookEvents();

        Activated += OnFirstActivated;
        Closed += OnClosed;
    }

    // ---------------------------------------------------------------- 初始化

    private void OnFirstActivated(object sender, WindowActivatedEventArgs args)
    {
        if (_ready)
            return;
        _ready = true;

        if (App.Config.ProtectFromCapture)
            WindowHelper.ProtectFromCapture(this);

        SetupHotkeys();

        if (!_ocr.IsAvailable)
        {
            SetStatus("OCR 不可用", "#FFDC2626");
            PreviewAnswer.Text = _ocr.UnavailableReason ?? "系统缺少 OCR 语言包";
        }
        else
        {
            SetStatus("OCR：" + _ocr.Name, "#FF166534");
        }

        _ = LoadCoursesAsync();

        // 上次是在监听状态就直接接着监听；没框选区域就别自动开跑
        bool resume = App.Config.AutoLoop && App.Config.Region is not null;
        UpdateLoopButtons(resume);
        if (resume)
            StartLoop();
    }

    private void HookEvents()
    {
        try
        {
            var tb = AppWindow.TitleBar;
            tb.ButtonBackgroundColor = Colors.Transparent;
            tb.ButtonInactiveBackgroundColor = Colors.Transparent;
        }
        catch
        {
        }
    }

    private void LoadConfigIntoUi()
    {
        var cfg = App.Config;

        UpdateLoopButtons(false);           // 构造阶段必然没在监听，真正的状态在首次激活时定
        StealthSwitch.IsOn = cfg.StealthMode;
        ProtectSwitch.IsOn = cfg.ProtectFromCapture;

        OpacitySlider.Value = Math.Clamp(cfg.OverlayOpacity * 100, 0, 100);
        OpacityLabel.Text = DescribeOpacity(OpacitySlider.Value);

        // 外观（字体颜色/字号/文字透明度/尺寸）在设置页里调，见 BuildOverlaySection

        // 直接改 SelectedIndex 会触发 OnModeChanged，那里再写一次配置也无害（值没变）
        ModeBox.SelectedIndex = cfg.Mode == WorkMode.Vision ? 1 : 0;

        UpdateRegionLabel();
        UpdateStats();
    }

    private async Task LoadCoursesAsync()
    {
        try
        {
            var courses = await App.Api.GetCoursesAsync();

            if (courses is null)
            {
                // 请求本身失败：多半是后端还没装 V2 模块，或者服务器地址少了路径
                SetStatus("题库模块未就绪", "#FFDC2626");
                PreviewAnswer.Text = "连不上 V2 题库接口，检查后端是否已部署并重启";
                PreviewDetail.Text = App.Config.ServerUrl + "/api/v2/qa/courses";
                SourceText.Text = "离线";
                return;
            }

            CourseBox.ItemsSource = courses;

            if (courses.Count == 0)
            {
                PreviewAnswer.Text = "后台还没有可选的课程";
                PreviewDetail.Text = "让管理员在 " + App.Config.ServerUrl + "/admin-qa.html 建课并授权";
                SetStatus("未配置课程", "#FFD97706");
                return;
            }

            var current = courses.FirstOrDefault(c => c.Id == App.Config.CourseId)
                          ?? courses.FirstOrDefault();
            if (current is not null)
            {
                CourseBox.SelectedItem = current;
                App.Config.CourseId = current.Id;
                App.Config.Save();
                SetStatus("已选择课程：" + current.Name, "#FF166534");
            }
        }
        catch (Exception ex)
        {
            CrashLog.Write("MainWindow.LoadCourses", ex);
        }
    }

    private void OnCourseChanged(object sender, SelectionChangedEventArgs e)
    {
        if (CourseBox.SelectedItem is not CourseInfo course)
            return;

        if (App.Config.CourseId == course.Id)
            return;

        App.Config.CourseId = course.Id;
        App.Config.Save();

        // 切课后旧答案、旧指纹、在途请求全部作废，避免把上一门课的答案显示到这一门课。
        _requestCts?.Cancel();
        _lastFrame = null;
        _lastFingerprint = "";
        _sameFrameTicks = 0;
        _currentCaptureId = "";
        _lastQuestionId = 0;
        _lastRevisionId = 0;
        FeedbackBtn.IsEnabled = false;
        HideAllOverlays();

        SetStatus("已切换课程：" + course.Name, "#FF166534");
    }

    // ---------------------------------------------------------------- 热键

    private void SetupHotkeys()
    {
        var hwnd = WindowHelper.Hwnd(this);
        if (hwnd == IntPtr.Zero)
            return;

        _wndProc = (h, msg, w, l, id, data) =>
        {
            if (msg == WM_HOTKEY)
            {
                switch (w.ToInt32())
                {
                    case HotkeyRecognize:
                        _ = RecognizeOnceAsync();
                        break;
                    case HotkeyLoop:
                        SetAutoLoop(!App.Config.AutoLoop);
                        break;
                    case HotkeyStealth:
                        StealthSwitch.IsOn = !StealthSwitch.IsOn;
                        break;
                    case HotkeyPanic:
                        // 应急：任何浮层出问题（白屏、挡住鼠标）按这个立刻清场
                        HideAllOverlays();
                        if (StealthSwitch.IsOn)
                            StealthSwitch.IsOn = false;
                        SetStatus("已隐藏所有浮层", "#FF6B7280");
                        break;
                }
                return IntPtr.Zero;
            }

            return DefSubclassProc(h, msg, w, l);
        };

        SetWindowSubclass(hwnd, _wndProc, (UIntPtr)101, IntPtr.Zero);

        RegisterHotKey(hwnd, HotkeyRecognize, MOD_ALT | MOD_NOREPEAT, 0x51);  // Alt+Q
        RegisterHotKey(hwnd, HotkeyLoop, MOD_ALT | MOD_NOREPEAT, 0x57);       // Alt+W
        RegisterHotKey(hwnd, HotkeyStealth, MOD_ALT | MOD_NOREPEAT, 0x44);    // Alt+D

        // 应急退出：Alt+Shift+D。浮层白屏/挡鼠标时靠它自救
        RegisterHotKey(hwnd, HotkeyPanic, MOD_ALT | MOD_SHIFT | MOD_NOREPEAT, 0x44);
    }

    private void ReleaseHotkeys()
    {
        var hwnd = WindowHelper.Hwnd(this);
        if (hwnd == IntPtr.Zero)
            return;

        UnregisterHotKey(hwnd, HotkeyRecognize);
        UnregisterHotKey(hwnd, HotkeyLoop);
        UnregisterHotKey(hwnd, HotkeyStealth);
        UnregisterHotKey(hwnd, HotkeyPanic);
    }

    // ---------------------------------------------------------------- 监听循环

    private void StartLoop()
    {
        if (_loopCts is not null)
            return;

        _loopCts = new CancellationTokenSource();
        SetStatus("监听中", "#FF166534");
        _ = Task.Run(() => LoopAsync(_loopCts.Token));
    }

    private void StopLoop()
    {
        _loopCts?.Cancel();
        _loopCts?.Dispose();
        _loopCts = null;
        SetStatus("已暂停", "#FF6B7280");
    }

    private async Task LoopAsync(CancellationToken ct)
    {
        while (!ct.IsCancellationRequested)
        {
            try
            {
                if (_working)
                {
                    // 请求还没回来，但屏幕已经翻页：让在途 capture_id 失效，
                    // 避免把上一题的答案显示到新页面上。
                    InvalidateIfFrameFlipped();
                }
                else if (App.Config.Region is { } region)
                {
                    await TickAsync(region, false, ct);
                }
            }
            catch (OperationCanceledException)
            {
                break;
            }
            catch
            {
                // 单帧失败不该让循环停下来
            }

            try
            {
                var delay = Math.Clamp(App.Config.IntervalMs, 200, 5000);
                await Task.Delay(delay, ct).ConfigureAwait(false);
            }
            catch
            {
                break;
            }
        }
    }

    /// <summary>请求在途时的轻量帧差：只判「是不是整页换了」，不做 OCR。</summary>
    private void InvalidateIfFrameFlipped()
    {
        if (_currentCaptureId.Length == 0 || App.Config.Region is not { } region)
            return;

        var frame = ScreenCapturer.CaptureGray(region, FrameDiff.W, FrameDiff.H);
        if (frame is null || _lastFrame is null)
            return;

        if (FrameDiff.HasChanged(_lastFrame, frame, FrameDiff.BusyCells))
        {
            _requestCts?.Cancel();
            _currentCaptureId = "";
            _clearOnStale = true;
        }
    }

    /// <summary>
    /// 一次检测周期。绝大多数情况下在「画面没变」那步就返回了 —— 这正是设计意图：
    /// 画面没变就不做 OCR，否则每秒跑一次 OCR 会把 CPU 吃满。
    ///
    /// 但闸门不能太粗：以前用 9×8 dHash 判「变没变」，换一行字指纹只差几位，
    /// 直接被当成没变，用户点了下一题也不触发 —— 只能手动识别。
    /// 现在用 64×64 逐格比较（见 FrameDiff），并在「没变」时允许重试两次，
    /// 因为 OCR 偶尔会把一帧读空。
    /// </summary>
    private async Task TickAsync(ScreenRect region, bool force, CancellationToken ct)
    {
        var frame = ScreenCapturer.CaptureGray(region, FrameDiff.W, FrameDiff.H);
        if (frame is null)
            return;

        bool changed = force || FrameDiff.HasChanged(_lastFrame, frame);

        if (changed)
        {
            _sameFrameTicks = 0;

            // 画面还在动（加载动画、弹窗渐入）就先等等，别把过渡态当成新题目
            if (!force)
            {
                await Task.Delay(ChangeThresholds.SettleDelay, ct).ConfigureAwait(false);

                var again = ScreenCapturer.CaptureGray(region, FrameDiff.W, FrameDiff.H);
                if (again is not null)
                {
                    // 只有「整页还在动」才放弃这一轮。用大阈值是为了别被一个闪烁的光标
                    // 或秒表数字卡住 —— 那种小改动该照样识别。
                    if (FrameDiff.HasChanged(frame, again, FrameDiff.BusyCells))
                    {
                        // 仍在变化，这一轮放弃；记下当前画面，下一轮接着判
                        _lastFrame = again;
                        return;
                    }

                    frame = again;
                }
            }
        }
        else
        {
            // 和上一帧一模一样。允许重试两次：上一次可能是 OCR 读空了，
            // 不是画面没问题。超过就安静等画面变化。
            if (_sameFrameTicks++ >= ChangeThresholds.MaxSameFrameRetries)
                return;
        }

        _lastFrame = frame;

        if (!force && DateTime.UtcNow - _lastTriggerUtc < ChangeThresholds.Debounce)
            return;

        await RecognizeRegionAsync(region, force, ct).ConfigureAwait(false);
    }

    private async Task RecognizeRegionAsync(ScreenRect region, bool force, CancellationToken ct)
    {
        if (_working)
            return;
        _working = true;
        _clearOnStale = false;

        var courseId = App.Config.CourseId ?? "";
        if (string.IsNullOrWhiteSpace(courseId))
        {
            _working = false;
            Post(() => SetStatus("请先选择课程", "#FFDC2626"));
            return;
        }

        _requestCts?.Dispose();
        _requestCts = CancellationTokenSource.CreateLinkedTokenSource(ct);
        var workCt = _requestCts.Token;

        // 这一帧是否真的换了题，要等 OCR 出来才知道。所以在确认之前不碰浮层 ——
        // 否则鼠标划过、滚动条动画都会让卡片闪一下「识别中…」再弹回上一题。
        bool answered = false;
        bool progressed = false;
        Post(() =>
        {
            BusyBar.Visibility = Visibility.Visible;
            SetStatus("识别中…", "#FF2563EB");
        });

        try
        {
            // 视觉模式不 OCR：整块图交给多模态模型做「结构化转录」，
            // 拿到题干/选项后再走同一条 V2 检索链路。
            if (App.Config.Mode == WorkMode.Vision)
            {
                progressed = true;
                Post(() =>
                {
                    SetStatus("AI 识图中…", "#FF2563EB");
                    ShowProgressOnOverlay("AI 识图中…");
                });

                var visionCaptureId = NewCaptureId();
                answered = await RecognizeByVisionAsync(region, courseId, visionCaptureId, workCt)
                    .ConfigureAwait(false)
                    && IsCurrentCapture(visionCaptureId, courseId);
                return;
            }

            var outcome = await _pipeline.RunAsync(region, App.Config.OcrScale, workCt).ConfigureAwait(false);
            if (outcome is null || outcome.Lines.Count == 0 || workCt.IsCancellationRequested)
                return;

            var question = QuestionParser.Parse(outcome.Lines);

            // 这一帧不像题目：可能是桌面图标、报错弹窗、加载占位。
            // 注意别把这一帧记成"已处理"—— 下一帧很可能就是真题。
            if (question.RawOcr.Length < 6)
                return;
            if (TextNormalizer.ChineseRatio(question.RawOcr) < 0.25 && question.Options.Count == 0)
                return;

            // 图太糊、或者根本没框到题目：认出来的东西撑不起一次检索。
            // 这时候送出去问 AI，只会拿到一个看起来很确定的错答案 —— 比不给答案更糟。
            // 手动识别（force）不受此限，用户都主动点了，就照他的意思跑。
            if (!force && outcome.Quality.IsPoor)
            {
                bool looksLikeQuestion = question.RawOcr.Length >= 6
                        && TextNormalizer.ChineseRatio(question.RawOcr) >= 0.25;

                // 文本像是题目，但引擎自己都没把握：直接让多模态模型看原图，
                // 比把"看不清"丢给用户更有用。
                if (App.Config.AutoVisionFallback && looksLikeQuestion)
                {
                    Post(() =>
                    {
                        SetStatus("OCR 置信度低，改用 AI 识图…", "#FFD97706");
                        ShowProgressOnOverlay("OCR 不准，改用 AI 识图中…");
                    });
                    _ = OcrDiagnostics.SaveAsync(outcome, region, question, "质量分过低，转 AI 识图");

                    // 先记指纹，避免同一帧因为 OCR 一直低分而反复走视觉模型。
                    _lastFingerprint = BuildFingerprint(question);
                    _lastTriggerUtc = DateTime.UtcNow;

                    progressed = true;
                    var fallbackCaptureId = NewCaptureId();
                    answered = await RecognizeByVisionAsync(region, courseId, fallbackCaptureId, workCt)
                        .ConfigureAwait(false)
                        && IsCurrentCapture(fallbackCaptureId, courseId);
                    return;
                }

                Post(() => SetStatus("这块看不清，建议重新框选", "#FFD97706"));
                _ = OcrDiagnostics.SaveAsync(outcome, region, question, "质量分过低，未作答");
                return;
            }

            var fingerprint = BuildFingerprint(question);

            if (!force && _lastFingerprint.Length > 0)
            {
                var sim = Similarity.Dice(fingerprint, _lastFingerprint);
                if (sim >= App.Config.ChangeThreshold)
                {
                    Post(() => SetStatus("监听中", "#FF166534"));
                    return;   // 还是同一题
                }
            }

            _lastFingerprint = fingerprint;
            _lastTriggerUtc = DateTime.UtcNow;

            // 确认是新题了，从这里开始才是用户要等的这段（查题库 / 问 AI）。
            // 状态由 Orchestrator 一步步推过来（检索中… → AI 作答…），
            // 这条只是补上它发声之前的空档。
            progressed = true;
            Post(() => ShowProgressOnOverlay("正在查答案…"));

            var captureId = NewCaptureId();
            var requestId = Guid.NewGuid().ToString("N");
            var result = await _orchestrator
                .ProcessAsync(question, courseId, captureId, requestId, workCt)
                .ConfigureAwait(false);

            if (result is null || workCt.IsCancellationRequested)
                return;

            // 迟到响应：切了课程或已经开始识别下一帧，答案不再上屏。
            if (!IsCurrentCapture(captureId, courseId))
                return;

            Post(() => Render(question, result));
            answered = true;

            // 留样只在两种情况：用户手动点的（他明确觉得有问题），或者这题没出答案。
            // 自动出对的那些不占磁盘，20 个名额留给真正需要看的。
            bool failed = result.Text.Length == 0 && result.Letter.Length == 0;
            if (force || failed)
                _ = OcrDiagnostics.SaveAsync(outcome, region, question, force ? "手动识别" : "未取到答案");
        }
        catch (OperationCanceledException)
        {
        }
        catch (Exception ex)
        {
            Post(() => SetStatus("出错：" + ex.Message, "#FFDC2626"));
        }
        finally
        {
            _working = false;

            // 空手回来（请求失败 / 被取消）：浮层退回上一题，
            // 否则「AI 思考中…」会一直挂着，看起来像卡死
            if (!answered && progressed)
            {
                if (_clearOnStale)
                {
                    _clearOnStale = false;
                    Post(HideAllOverlays);
                }
                else
                {
                    Post(EndProgressOnOverlay);
                }
            }

            Post(() =>
            {
                BusyBar.Visibility = Visibility.Collapsed;
                if (StatusLabel.Text is "识别中…" or "检索中…" or "AI 转录题目…" or "AI 识图中…")
                    SetStatus("监听中", "#FF166534");
            });

            var finished = _requestCts;
            _requestCts = null;
            finished?.Dispose();
        }
    }

    /// <summary>
    /// 视觉模式的一次识别：截图 → 缩到模型舒服的尺寸 → PNG → base64 → 模型。
    ///
    /// 不做灰度/二值化那套预处理 —— 那是给 OCR 引擎打工的，多模态模型看的本来就是
    /// 彩色原图，反倒要靠颜色分辨"红笔标出的正确选项"这类信息。
    /// </summary>
    private async Task<bool> RecognizeByVisionAsync(
        ScreenRect region, string courseId, string captureId, CancellationToken ct)
    {
        var shot = ScreenCapturer.Capture(region);
        if (shot is null)
            return false;

        var fit = ImageCodec.Fit(shot, VisionMaxSide);
        var png = await ImageCodec.EncodePngAsync(fit).ConfigureAwait(false);
        if (png is null || ct.IsCancellationRequested)
            return false;

        _lastTriggerUtc = DateTime.UtcNow;

        var result = await _orchestrator
            .ProcessImageAsync(ImageCodec.ToDataUrl(png), courseId, captureId,
                Guid.NewGuid().ToString("N"), ct)
            .ConfigureAwait(false);

        if (ct.IsCancellationRequested || !IsCurrentCapture(captureId, courseId))
            return false;

        // 视觉模式没有客户端的题干/选项，伪造一个空壳只是为了复用 Render 的呈现逻辑
        var shell = new ParsedQuestion
        {
            Type = result.Type,
            Stem = "",
            RawOcr = "",
        };

        Post(() => Render(shell, result));
        return true;
    }

    // ---------------------------------------------------------------- 工作模式 / 测试

    private void OnModeChanged(object sender, SelectionChangedEventArgs e)
    {
        if (ModeBox is null)
            return;

        var mode = ModeBox.SelectedIndex == 1 ? WorkMode.Vision : WorkMode.Ocr;
        if (App.Config.Mode != mode)
        {
            App.Config.Mode = mode;
            App.Config.Save();
        }

        // 两种模式的"上一帧"含义不同，切换时清掉，免得新题被当成旧题吞掉
        _lastFrame = null;
        _lastFingerprint = "";
        _sameFrameTicks = 0;

        if (_ready)
            SetStatus(mode == WorkMode.Vision ? "已切到 AI 识图" : "已切到 OCR 识别", "#FF166534");
    }

    private async void OnTestClick(object sender, RoutedEventArgs e)
    {
        try
        {
            await ShowTestDialogAsync();
        }
        catch (Exception ex)
        {
            CrashLog.Write("MainWindow.Test", ex);
            SetStatus("测试失败：" + ex.Message, "#FFDC2626");
        }
    }

    /// <summary>
    /// 框一块区域，分别试 OCR 和 AI 识图，把结果摊开给你看。
    ///
    /// 存在的理由很具体：识别不准时，用户只能描述成"感觉不对"，而这个窗口能同时给出
    /// 框的原图、OCR 实际看到的那张处理图、质量分、以及模型的原话。
    /// 200% 缩放框歪的那种问题，看一眼预览就知道。
    /// </summary>
    private async Task ShowTestDialogAsync()
    {
        if (App.Config.Region is not { } region || region.IsEmpty)
        {
            SetStatus("先框选题目区域再测试", "#FFD97706");
            return;
        }

        var muted = new SolidColorBrush(Windows.UI.Color.FromArgb(255, 107, 114, 128));

        var preview = new Image
        {
            Height = 180,
            Stretch = Stretch.Uniform,
            HorizontalAlignment = HorizontalAlignment.Left,
        };

        var meta = new TextBlock
        {
            Text = $"{region.Width} × {region.Height} px  ·  左上角 {region.X}, {region.Y}",
            FontSize = 10.5,
            Foreground = muted,
            TextWrapping = TextWrapping.Wrap,
        };

        var output = new TextBlock
        {
            Text = "点下面任一按钮开始。先看预览图对不对得上你想框的地方。",
            FontSize = 12,
            TextWrapping = TextWrapping.Wrap,
            IsTextSelectionEnabled = true,
        };

        var scroller = new ScrollViewer
        {
            Content = output,
            MaxHeight = 240,
            VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
        };

        var btnOcr = new Button { Content = "测试 OCR" };
        var btnVision = new Button { Content = "测试视觉转录" };

        var buttons = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
        buttons.Children.Add(btnOcr);
        buttons.Children.Add(btnVision);

        var panel = new StackPanel { Spacing = 10, Width = 470 };
        panel.Children.Add(preview);
        panel.Children.Add(meta);
        panel.Children.Add(buttons);
        panel.Children.Add(scroller);

        var dialog = new ContentDialog
        {
            Title = "测试识别效果",
            Content = panel,
            CloseButtonText = "关闭",
            DefaultButton = ContentDialogButton.Close,
            XamlRoot = Content.XamlRoot,
        };

        void Busy(bool busy)
        {
            btnOcr.IsEnabled = !busy;
            btnVision.IsEnabled = !busy;
        }

        // 先铺一张原图。预览和坐标并列显示，框歪了一眼就能看出来。
        var shot = ScreenCapturer.Capture(region);
        if (shot is not null)
            preview.Source = await ToSourceAsync(shot);

        btnOcr.Click += async (_, _) =>
        {
            Busy(true);
            output.Text = "OCR 识别中…";
            try
            {
                var outcome = await _pipeline.RunAsync(region, App.Config.OcrScale, CancellationToken.None);
                if (outcome is null)
                {
                    output.Text = "OCR 不可用（系统缺少中文 OCR 语言包）";
                    return;
                }

                // 换成"实际送进引擎的那张图"—— 这才是 OCR 眼里的世界
                if (outcome.Image is not null)
                    preview.Source = await ToSourceAsync(outcome.Image);

                var q = QuestionParser.Parse(outcome.Lines);

                var sb = new StringBuilder();
                sb.AppendLine($"引擎 {_ocr.Name}");
                sb.AppendLine($"质量分 {outcome.Quality.Score:0.00}   {outcome.Variant} · {outcome.Scale:0.0}x · 第 {outcome.Attempts} 次 · {outcome.ElapsedMs}ms");
                sb.AppendLine($"字数 {outcome.Quality.Chars} · 行 {outcome.Quality.Lines} · 中文 {outcome.Quality.ChineseRatio:P0} · 行高 {outcome.Quality.MedianLineHeight:0}px");
                sb.AppendLine();
                sb.AppendLine($"题型 {q.Type}    选项 {q.Options.Count}    完整 {(q.IsComplete ? "是" : "否")}");
                if (!q.IsComplete)
                    sb.AppendLine($"原因 {q.IncompleteReason}");
                sb.AppendLine("题干：" + q.Stem.Replace("\n", " / "));
                foreach (var o in q.Options)
                    sb.AppendLine($"    {o.Key}. {o.Text}");
                sb.AppendLine();
                sb.AppendLine("---- OCR 原始行 ----");
                foreach (var line in outcome.Lines)
                    sb.AppendLine(line.Text);

                output.Text = sb.ToString();
            }
            catch (Exception ex)
            {
                output.Text = "OCR 测试失败：" + ex.Message;
            }
            finally
            {
                Busy(false);
            }
        };

        btnVision.Click += async (_, _) =>
        {
            Busy(true);
            output.Text = "请求视觉模型转录…";

            try
            {
                if (string.IsNullOrWhiteSpace(App.Config.CourseId))
                {
                    output.Text = "先选择课程，再测试视觉转录";
                    return;
                }

                var s2 = ScreenCapturer.Capture(region);
                if (s2 is null)
                {
                    output.Text = "截图失败";
                    return;
                }

                var fit = ImageCodec.Fit(s2, VisionMaxSide);
                var png = await ImageCodec.EncodePngAsync(fit);
                if (png is null)
                {
                    output.Text = "PNG 编码失败";
                    return;
                }

                preview.Source = await ToSourceAsync(fit);

                var sw = Stopwatch.StartNew();
                var tr = await App.Api.TranscribeAsync(
                    App.Config.CourseId ?? "", ImageCodec.ToDataUrl(png));
                sw.Stop();

                if (tr.State != "transcribed")
                {
                    output.Text = $"转录失败（{tr.State}）：{tr.Detail ?? "模型没有返回可用题目"}";
                    return;
                }

                var sb = new StringBuilder();
                sb.AppendLine($"模型 {tr.Model ?? "?"} · 请求 {sw.ElapsedMilliseconds}ms");
                sb.AppendLine($"图片 {fit.Width}×{fit.Height} · PNG {png.Length / 1024} KB · base64 约 {png.Length * 4 / 3 / 1024} KB");
                sb.AppendLine();
                sb.AppendLine($"type       {tr.Type}");
                sb.AppendLine($"stem       {tr.Stem}");
                foreach (var o in tr.Options)
                    sb.AppendLine($"option     {o.Label}. {o.Text}");
                sb.AppendLine($"confidence {tr.Confidence:0.00}");

                output.Text = sb.ToString();
            }
            catch (ApiException apiEx)
            {
                output.Text = $"请求失败（HTTP {(int)apiEx.Status}）：{apiEx.Message}";
            }
            catch (Exception ex)
            {
                output.Text = "视觉转录测试失败：" + ex.Message;
            }
            finally
            {
                Busy(false);
            }
        };

        await dialog.ShowAsync();
    }

    private static async Task<SoftwareBitmapSource?> ToSourceAsync(CapturedImage image)
    {
        try
        {
            var buffer = CryptographicBuffer.CreateFromByteArray(image.Bgra);
            var bitmap = SoftwareBitmap.CreateCopyFromBuffer(
                buffer, BitmapPixelFormat.Bgra8, image.Width, image.Height, BitmapAlphaMode.Ignore);

            var source = new SoftwareBitmapSource();
            await source.SetBitmapAsync(bitmap);
            return source;
        }
        catch
        {
            return null;
        }
    }

    // ---------------------------------------------------------------- 呈现

    private void Render(ParsedQuestion question, AnswerResult result)
    {
        // 课程名进详情：悬浮窗/隐蔽卡片上也应该能看出这条答案属于哪门课。
        if (CourseBox.SelectedItem is CourseInfo course
            && result.Detail.Length > 0
            && !result.Detail.StartsWith(course.Name + " · ", StringComparison.Ordinal))
        {
            result.Detail = course.Name + " · " + result.Detail;
        }

        UpdatePreview(question, result);

        // 只有服务端给过 question_id 的答案才能反馈；纯本地失败没有可反馈对象。
        _lastQuestionId = result.QuestionId;
        _lastRevisionId = result.RevisionId;
        _lastCourseId = App.Config.CourseId ?? "";
        FeedbackBtn.IsEnabled = _lastQuestionId > 0;

        if (App.Config.StealthMode)
            ShowStealth(result);
        else
            ShowOverlay(result);

        AutoCopy(result);

        UpdateStats();
        App.Config.Save();
    }

    /// <summary>
    /// 填空题 / 简答题出答案后自动进剪贴板。
    ///
    /// 只对「要自己打字」的题生效：判断题、单选、多选的答案是一个字母，
    /// 用户点一下就完了；硬复制过去反而毁掉他自己刚复制的东西。
    ///
    /// 每道新题只跑一次 —— Render 只在新题（或手动识别）时被调用，
    /// 循环里逐帧比对不会走到这里。
    /// </summary>
    private void AutoCopy(AnswerResult result)
    {
        if (!App.Config.AutoCopyAnswer || !result.IsSubjective)
            return;

        var text = result.CopyText;
        if (text.Length == 0)
            return;

        bool ok = ClipboardWriter.SetText(text);

        // 隐蔽模式让浮层自己打一句「已复制」，两处提示只留一处
        if (App.Config.StealthMode)
        {
            _stealth?.NotifyCopied(ok);
            return;
        }

        if (!ok)
            return;

        const string Copied = "答案已复制到剪贴板";
        SetStatus(Copied, "#FF166534");

        // 状态栏上这句挂着会让人以为程序卡在这一步，2 秒后自动收回
        _ = DispatcherQueue.TryEnqueue(async () =>
        {
            await Task.Delay(2000);
            if (StatusLabel.Text == Copied)
                SetStatus("监听中", "#FF166534");
        });
    }

    private void UpdatePreview(ParsedQuestion question, AnswerResult result)
    {
        if (result.Text.Length == 0 && result.Letter.Length == 0)
        {
            bool review = result.State == "needs_review";
            PreviewLetter.Text = review ? "?" : "!";
            PreviewAnswer.Text = result.Detail;
            PreviewDetail.Text = "";
            SourceText.Text = review ? "待核验" : "失败";
            SourceBadge.Background = new SolidColorBrush(review
                ? Windows.UI.Color.FromArgb(255, 146, 64, 14)
                : Windows.UI.Color.FromArgb(255, 127, 29, 29));
            return;
        }

        // 视觉模式下拿不到选项表，只能凭答案自带的字母判断；再用 question.Options.Count
        // 当依据的话，识图模式会永远显示一个假的 "A"。
        PreviewLetter.Text = result.Letter.Length > 0
            ? result.Letter
            : (question.Type == QuestionType.Judge ? Truncate(result.Text, 1) : "—");

        PreviewAnswer.Text = Truncate(result.Text, 30);
        PreviewDetail.Text = result.Detail;
        SourceText.Text = result.Source.Length > 0 ? result.Source : "—";

        SourceBadge.Background = new SolidColorBrush(result.Source switch
        {
            "题库" => Windows.UI.Color.FromArgb(255, 22, 101, 52),
            "题库·待核验" => Windows.UI.Color.FromArgb(255, 180, 83, 9),
            "AI" => Windows.UI.Color.FromArgb(255, 30, 64, 175),
            _ => Windows.UI.Color.FromArgb(255, 30, 41, 59),
        });
    }

    /// <summary>把运行状态写进当前这块浮层（隐蔽卡片或右下角小窗）。</summary>
    private void ShowProgressOnOverlay(string text)
    {
        if (App.Config.StealthMode)
            _stealth?.ShowProgress(text);
        else
            _overlay?.ShowProgress(text);
    }

    /// <summary>本次识别没拿到答案时的收场：浮层退回上一题，别把「AI 思考中…」永久挂在那儿。</summary>
    private void EndProgressOnOverlay()
    {
        if (App.Config.StealthMode)
            _stealth?.EndProgress();
        else
            _overlay?.EndProgress();
    }

    private void ShowOverlay(AnswerResult result)
    {
        if (_stealth is not null)
        {
            _stealth.Close();
            _stealth = null;
        }

        _overlay ??= new OverlayWindow();
        _overlay.Render(result);
        _overlay.Activate();
    }

    private void ShowStealth(AnswerResult result)
    {
        if (_overlay is not null)
        {
            _overlay.Close();
            _overlay = null;
        }

        _stealth ??= new StealthWindow();
        // 不调 Activate：会把键盘焦点从题目软件抢走
        _stealth.Render(result);
    }

    /// <summary>
    /// 「是不是同一题」的指纹：题型 + 题干 + 全部选项（含屏幕顺序）。
    ///
    /// 只比题干会被模板题骗过去 —— 「下列说法正确的是」这种句子在整张卷子里
    /// 重复十几次，光比题干就永远是同一题，新题被静默丢掉，用户只能手动识别。
    /// 选项也进指纹之后，题干雷同、选项不同的两道题会被正确区分开。
    /// 注意：这里必须保留顺序，和题库指纹（排序后）的用途相反。
    /// </summary>
    private static string BuildFingerprint(ParsedQuestion q)
    {
        var sb = new StringBuilder(q.Stem ?? "");
        sb.Append('|').Append(q.Type);
        foreach (var o in q.Options)
            sb.Append('|').Append(o.Key).Append(':').Append(o.Text);

        return TextNormalizer.Normalize(sb.ToString());
    }

    /// <summary>开始处理一帧：生成新的 capture_id，同时让所有更早的在途响应失效。</summary>
    private string NewCaptureId()
    {
        _currentCaptureId = Guid.NewGuid().ToString("N");
        return _currentCaptureId;
    }

    private bool IsCurrentCapture(string captureId, string courseId)
        => captureId.Length > 0
           && string.Equals(captureId, _currentCaptureId, StringComparison.Ordinal)
           && string.Equals(courseId, App.Config.CourseId, StringComparison.Ordinal);

    private static string Truncate(string s, int max)
    {
        if (string.IsNullOrEmpty(s))
            return "";
        s = s.Replace('\n', ' ').Trim();
        return s.Length <= max ? s : s[..max] + "…";
    }

    // ---------------------------------------------------------------- 交互

    private async void OnSelectRegionClick(object sender, RoutedEventArgs e)
    {
        HideAllOverlays();

        var picker = new RegionSelectorWindow();
        var rect = await picker.PickAsync();

        if (rect is null || rect.Value.IsEmpty)
        {
            Post(() => SetStatus("已取消框选", "#FF6B7280"));
            return;
        }

        App.Config.Region = rect.Value;
        App.Config.Save();

        _lastFrame = null;
        _lastFingerprint = "";
        _sameFrameTicks = 0;

        UpdateRegionLabel();
        SetStatus("监听中", "#FF166534");

        // 框完立刻验一眼：框歪了、缩放算错了，看预览就知道，不用等它认错题才发现
        await ShowTestDialogAsync();
    }

    private async void OnRecognizeClick(object sender, RoutedEventArgs e) => await RecognizeOnceAsync();

    private async void OnFeedbackClick(object sender, RoutedEventArgs e)
    {
        if (_lastQuestionId <= 0 || string.IsNullOrWhiteSpace(_lastCourseId))
        {
            SetStatus("没有可反馈的题目", "#FFD97706");
            return;
        }

        FeedbackBtn.IsEnabled = false;
        SetStatus("正在提交反馈…", "#FF2563EB");

        var (ok, message) = await App.Api.SendFeedbackAsync(new FeedbackRequest
        {
            CourseId = _lastCourseId,
            QuestionId = _lastQuestionId,
            RevisionId = _lastRevisionId,
            Kind = "wrong",
            Note = "",
        });

        if (ok)
        {
            SetStatus("已反馈，管理员核对后会停止复用该答案", "#FF166534");
            return;
        }

        FeedbackBtn.IsEnabled = true;
        SetStatus("反馈失败：" + message, "#FFDC2626");
    }

    private async Task RecognizeOnceAsync()
    {
        if (string.IsNullOrWhiteSpace(App.Config.CourseId))
        {
            SetStatus("请先选择课程", "#FFDC2626");
            return;
        }

        if (App.Config.Region is not { } region)
        {
            SetStatus("请先框选题目区域", "#FFDC2626");
            return;
        }

        _lastFrame = null;
        _lastFingerprint = "";
        _sameFrameTicks = 0;

        try
        {
            await TickAsync(region, true, CancellationToken.None);
        }
        catch
        {
        }
    }

    private async void OnSettingsClick(object sender, RoutedEventArgs e)
    {
        try
        {
            var dialog = new ContentDialog
            {
                Title = "账户与连接",
                Content = BuildAccountPanel(),
                PrimaryButtonText = "退出登录",
                SecondaryButtonText = "清除框选",
                CloseButtonText = "关闭",
                DefaultButton = ContentDialogButton.Close,
                XamlRoot = Content.XamlRoot,
            };

            var result = await dialog.ShowAsync();

            if (result == ContentDialogResult.Primary)
                DoLogout();
            else if (result == ContentDialogResult.Secondary)
                ClearRegion();
        }
        catch (Exception ex)
        {
            CrashLog.Write("MainWindow.Settings", ex);
        }
    }

    private StackPanel BuildAccountPanel()
    {
        var panel = new StackPanel { Spacing = 14, MinWidth = 320 };

        void Add(string label, string value)
        {
            var block = new StackPanel { Spacing = 3 };
            block.Children.Add(new TextBlock
            {
                Text = label,
                FontSize = 11,
                Foreground = new SolidColorBrush(Windows.UI.Color.FromArgb(255, 107, 114, 128)),
            });
            block.Children.Add(new TextBlock
            {
                Text = value,
                FontSize = 13,
                TextWrapping = TextWrapping.Wrap,
                Foreground = new SolidColorBrush(Windows.UI.Color.FromArgb(255, 20, 23, 28)),
            });
            panel.Children.Add(block);
        }

        Add("账号", App.Session.DisplayName);
        Add("服务器", App.Config.ServerUrl);
        Add("今日", $"{App.Config.TodayCount} 题 · 命中 {App.Config.TodayHit}");
        Add("热键", "Alt+Q 识别 · Alt+W 循环 · Alt+D 隐蔽模式 · Alt+Shift+D 应急隐藏");
        Add("后端自检", App.Config.ServerUrl + "/api/v2/qa/courses");

        panel.Children.Add(BuildOverlaySection());
        panel.Children.Add(BuildDiagnosticsSection());

        return panel;
    }

    /// <summary>设置页里的诊断区：留样开关 + 打开目录。</summary>
    private UIElement BuildDiagnosticsSection()
    {
        var muted = new SolidColorBrush(Windows.UI.Color.FromArgb(255, 107, 114, 128));

        var box = new StackPanel { Spacing = 8, Margin = new Thickness(0, 4, 0, 0) };

        box.Children.Add(new TextBlock
        {
            Text = "识别诊断",
            FontSize = 11,
            Foreground = muted,
        });

        box.Children.Add(new TextBlock
        {
            Text = "默认关闭。开启后，最近 20 次的截图和识别文本只留在本机，用于排查识别问题；截图里可能包含框选区域外的界面内容，别把目录发给不相关的人。",
            FontSize = 10.5,
            TextWrapping = TextWrapping.Wrap,
            Foreground = muted,
        });

        var row = new Grid();
        row.Children.Add(new TextBlock
        {
            Text = "保存识别样本",
            FontSize = 12,
            VerticalAlignment = VerticalAlignment.Center,
        });

        var toggle = new ToggleSwitch
        {
            IsOn = App.Config.SaveDiagnostics,
            HorizontalAlignment = HorizontalAlignment.Right,
            VerticalAlignment = VerticalAlignment.Center,
            OnContent = "",
            OffContent = "",
        };
        toggle.Toggled += (_, _) =>
        {
            App.Config.SaveDiagnostics = toggle.IsOn;
            OcrDiagnostics.Enabled = toggle.IsOn;
            App.Config.Save();
        };
        row.Children.Add(toggle);
        box.Children.Add(row);

        var open = new Button
        {
            Content = "打开诊断目录",
            HorizontalAlignment = HorizontalAlignment.Stretch,
        };
        open.Click += (_, _) => OpenDiagnosticsFolder();
        box.Children.Add(open);

        return box;
    }

    private void OpenDiagnosticsFolder()
    {
        try
        {
            Directory.CreateDirectory(OcrDiagnostics.Dir);
            Process.Start(new ProcessStartInfo
            {
                FileName = OcrDiagnostics.Dir,
                UseShellExecute = true,
            });
        }
        catch (Exception ex)
        {
            SetStatus("打不开目录：" + ex.Message, "#FFDC2626");
        }
    }

    /// <summary>设置页里的浮层设置：点击穿透、外观（颜色/字号/文字透明度/尺寸）、位置复位。</summary>
    private UIElement BuildOverlaySection()
    {
        var box = new StackPanel { Spacing = 8, Margin = new Thickness(0, 4, 0, 0) };

        box.Children.Add(new TextBlock
        {
            Text = "答案浮层",
            FontSize = 11,
            Foreground = new SolidColorBrush(Windows.UI.Color.FromArgb(255, 107, 114, 128)),
        });

        var row = new Grid();
        row.Children.Add(new TextBlock
        {
            Text = "点击穿透（开启后无法拖动、也无法点浮层复制）",
            FontSize = 12,
            TextWrapping = TextWrapping.Wrap,
            Width = 210,
            VerticalAlignment = VerticalAlignment.Center,
        });

        var toggle = new ToggleSwitch
        {
            IsOn = App.Config.StealthClickThrough,
            HorizontalAlignment = HorizontalAlignment.Right,
            VerticalAlignment = VerticalAlignment.Center,
            OnContent = "",
            OffContent = "",
        };
        toggle.Toggled += (_, _) =>
        {
            App.Config.StealthClickThrough = toggle.IsOn;
            App.Config.Save();
        };
        row.Children.Add(toggle);
        box.Children.Add(row);

        // ---- 自动复制 ----
        box.Children.Add(new TextBlock
        {
            Text = "填空 / 简答出答案后自动进剪贴板；选择题不复制（答案是个字母，复制过去没意义）。\n隐蔽模式下点一下浮层也能手动复制。",
            FontSize = 10.5,
            TextWrapping = TextWrapping.Wrap,
            Foreground = new SolidColorBrush(Windows.UI.Color.FromArgb(255, 107, 114, 128)),
        });

        var copyRow = new Grid();
        copyRow.Children.Add(new TextBlock
        {
            Text = "自动复制答案",
            FontSize = 12,
            VerticalAlignment = VerticalAlignment.Center,
        });

        var copyToggle = new ToggleSwitch
        {
            IsOn = App.Config.AutoCopyAnswer,
            HorizontalAlignment = HorizontalAlignment.Right,
            VerticalAlignment = VerticalAlignment.Center,
            OnContent = "",
            OffContent = "",
        };
        copyToggle.Toggled += (_, _) =>
        {
            App.Config.AutoCopyAnswer = copyToggle.IsOn;
            App.Config.Save();
        };
        copyRow.Children.Add(copyToggle);
        box.Children.Add(copyRow);

        // ---- 外观：普通小窗和隐蔽模式浮层共用同一套设置 ----
        box.Children.Add(new TextBlock
        {
            Text = "外观（两种浮层共用）",
            FontSize = 11,
            Margin = new Thickness(0, 6, 0, 0),
            Foreground = new SolidColorBrush(Windows.UI.Color.FromArgb(255, 107, 114, 128)),
        });

        var colorRow = new Grid();
        colorRow.Children.Add(new TextBlock
        {
            Text = "字体颜色",
            FontSize = 12,
            VerticalAlignment = VerticalAlignment.Center,
        });

        var colorPreview = new Border
        {
            Width = 18,
            Height = 18,
            CornerRadius = new CornerRadius(4),
            BorderThickness = new Thickness(1),
            BorderBrush = new SolidColorBrush(Windows.UI.Color.FromArgb(255, 51, 65, 85)),
        };

        var colorBox = new TextBox
        {
            Width = 92,
            Height = 32,
            Text = TryNormalizeHex(App.Config.OverlayFontColor, out var colorHex) ? colorHex : "#FFFFFF",
            PlaceholderText = "#RRGGBB",
        };
        colorPreview.Background = new SolidColorBrush(ColorFromHex(colorBox.Text));

        colorBox.TextChanged += (_, _) =>
        {
            if (!TryNormalizeHex(colorBox.Text, out var value))
                return;

            colorPreview.Background = new SolidColorBrush(ColorFromHex(value));
            App.Config.OverlayFontColor = value;
            ApplyOverlayAppearance();
            App.Config.Save();
        };

        var colorStack = new StackPanel
        {
            Orientation = Orientation.Horizontal,
            Spacing = 8,
            HorizontalAlignment = HorizontalAlignment.Right,
            VerticalAlignment = VerticalAlignment.Center,
        };
        colorStack.Children.Add(colorPreview);
        colorStack.Children.Add(colorBox);
        colorRow.Children.Add(colorStack);
        box.Children.Add(colorRow);

        AddSliderRow("答案字号", 20, 100, 2, Math.Clamp(App.Config.OverlayFontSize, 20, 100),
            v => ((int)Math.Round(v)).ToString(), v =>
            {
                App.Config.OverlayFontSize = Math.Round(v);
                ApplyOverlayAppearance();
                App.Config.Save();
            });

        AddSliderRow("文字透明度", 20, 100, 5, Math.Clamp(App.Config.OverlayTextOpacity * 100, 20, 100),
            v => $"{(int)Math.Round(v)}%", v =>
            {
                App.Config.OverlayTextOpacity = Math.Round(v) / 100.0;
                ApplyOverlayAppearance();
                App.Config.Save();
            });

        AddSliderRow("浮层大小", 70, 160, 5, Math.Clamp(App.Config.OverlayScale * 100, 70, 160),
            v => $"{(int)Math.Round(v)}%", v =>
            {
                App.Config.OverlayScale = Math.Round(v) / 100.0;
                ApplyOverlayAppearance();
                App.Config.Save();
            });

        var reset = new Button
        {
            Content = "把浮层复位到屏幕中央",
            HorizontalAlignment = HorizontalAlignment.Stretch,
        };
        reset.Click += (_, _) => ResetOverlayPositions();
        box.Children.Add(reset);

        void AddSliderRow(string title, double min, double max, double step, double value,
            Func<double, string> format, Action<double> apply)
        {
            var grid = new Grid();

            grid.Children.Add(new TextBlock
            {
                Text = title,
                FontSize = 12,
                VerticalAlignment = VerticalAlignment.Center,
            });

            var slider = new Slider
            {
                Width = 150,
                Minimum = min,
                Maximum = max,
                StepFrequency = step,
                Value = value,
                VerticalAlignment = VerticalAlignment.Center,
            };

            var label = new TextBlock
            {
                Text = format(value),
                FontSize = 11,
                MinWidth = 48,
                TextAlignment = TextAlignment.Right,
                VerticalAlignment = VerticalAlignment.Center,
            };

            var stack = new StackPanel
            {
                Orientation = Orientation.Horizontal,
                Spacing = 8,
                HorizontalAlignment = HorizontalAlignment.Right,
                VerticalAlignment = VerticalAlignment.Center,
            };
            stack.Children.Add(slider);
            stack.Children.Add(label);
            grid.Children.Add(stack);

            slider.ValueChanged += (_, e) =>
            {
                label.Text = format(e.NewValue);
                apply(e.NewValue);
            };

            box.Children.Add(grid);
        }

        return box;
    }

    /// <summary>把拖丢了的浮层拉回屏幕中央。</summary>
    private void ResetOverlayPositions()
    {
        App.Config.StealthLeft = -1;
        App.Config.StealthTop = -1;
        App.Config.OverlayLeft = -1;
        App.Config.OverlayTop = -1;
        App.Config.Save();

        _stealth?.ResetPosition();
        _overlay?.ResetPosition();

        SetStatus("浮层已复位到屏幕中央", "#FF6B7280");
    }

    private void DoLogout()
    {
        StopLoop();
        _requestCts?.Cancel();
        HideAllOverlays();

        App.Config.Token = null;
        App.Config.Username = null;
        App.Config.Nickname = null;
        App.Config.Save();

        App.Session.SignOut();
        App.ShowLogin();
    }

    private void ClearRegion()
    {
        App.Config.Region = null;
        App.Config.Save();

        _lastFrame = null;
        _lastFingerprint = "";
        _sameFrameTicks = 0;
        UpdateRegionLabel();
        SetStatus("已清除框选区域", "#FF6B7280");
    }

    // ---------------------------------------------------------------- 开始 / 暂停

    private void OnStartClick(object sender, RoutedEventArgs e) => SetAutoLoop(true);

    private void OnPauseClick(object sender, RoutedEventArgs e) => SetAutoLoop(false);

    /// <summary>
    /// 开始/暂停的唯一入口（按钮、Alt+W、启动续跑都走这里），
    /// 免得按钮状态和实际循环状态对不上。
    /// </summary>
    private void SetAutoLoop(bool on, bool save = true)
    {
        if (on && App.Config.Region is null)
        {
            SetStatus("请先框选题目区域", "#FFDC2626");
            UpdateLoopButtons(false);
            return;
        }

        if (on && string.IsNullOrWhiteSpace(App.Config.CourseId))
        {
            SetStatus("请先选择课程", "#FFDC2626");
            UpdateLoopButtons(false);
            return;
        }

        App.Config.AutoLoop = on;
        if (save)
            App.Config.Save();

        if (on)
        {
            // 重新开始时丢掉上一帧：屏幕上正显示的那道题应该马上被识别一次，
            // 而不是等用户翻页才动
            _lastFrame = null;
            _sameFrameTicks = 0;
            StartLoop();
        }
        else
        {
            StopLoop();
        }

        UpdateLoopButtons(on);
    }

    private void UpdateLoopButtons(bool running)
    {
        // 状态只靠「哪个可点」表达：跑着的时候开始变灰、暂停可点，反之亦然
        StartBtn.IsEnabled = !running;
        PauseBtn.IsEnabled = running;
    }

    private void OnStealthToggled(object sender, RoutedEventArgs e)
    {
        App.Config.StealthMode = StealthSwitch.IsOn;
        App.Config.Save();

        if (StealthSwitch.IsOn)
        {
            _overlay?.Close();
            _overlay = null;
        }
        else
        {
            _stealth?.Close();
            _stealth = null;
        }
    }

    private void OnProtectToggled(object sender, RoutedEventArgs e)
    {
        App.Config.ProtectFromCapture = ProtectSwitch.IsOn;
        App.Config.Save();

        if (ProtectSwitch.IsOn)
            WindowHelper.ProtectFromCapture(this);
        else
            WindowHelper.DisableProtection(this);
    }

    /// <summary>外观改动同时作用于普通小窗和隐蔽模式浮层。</summary>
    private void ApplyOverlayAppearance()
    {
        _overlay?.ApplyAppearance();
        _stealth?.ApplyAppearance();
    }

    private static bool TryNormalizeHex(string? text, out string normalized)
    {
        string value = (text ?? "").Trim().TrimStart('#');
        if (value.Length == 6
            && int.TryParse(value, System.Globalization.NumberStyles.HexNumber, null, out _))
        {
            normalized = "#" + value.ToUpperInvariant();
            return true;
        }

        normalized = "";
        return false;
    }

    private static Windows.UI.Color ColorFromHex(string? text, byte alpha = 255)
    {
        string value = (text ?? "").Trim().TrimStart('#');
        if (value.Length == 6
            && int.TryParse(value, System.Globalization.NumberStyles.HexNumber, null, out int rgb))
        {
            return Windows.UI.Color.FromArgb(alpha,
                (byte)((rgb >> 16) & 0xFF), (byte)((rgb >> 8) & 0xFF), (byte)(rgb & 0xFF));
        }

        return Windows.UI.Color.FromArgb(alpha, 255, 255, 255);
    }

    private void OnOpacityChanged(object sender, RangeBaseValueChangedEventArgs e)
    {
        // XAML 解析阶段就会进来一次：Slider 的 Minimum 赋值时，默认 Value=0 可能被拉起，
        // 于是 ValueChanged 提前触发 —— 那时 OpacityLabel 还没被创建出来。
        // 不挡这一下，整个窗口会在 InitializeComponent 里抛 NRE，外面只会看到
        // "Failed to assign to property RangeBase.Minimum" 这种完全对不上号的错误。
        if (OpacityLabel is null)
            return;

        var pct = (int)Math.Round(e.NewValue);
        OpacityLabel.Text = DescribeOpacity(pct);

        App.Config.OverlayOpacity = pct / 100.0;

        // 两种呈现方式共用这一个设置：0 就是「完全不要背景色」
        _overlay?.SetOpacity(pct / 100.0);
        _stealth?.SetOpacity(pct / 100.0);
    }

    private static string DescribeOpacity(double percent)
        => percent <= 0 ? "0% · 无背景" : $"{(int)Math.Round(percent)}%";

    // ---------------------------------------------------------------- 状态显示

    private void SetStatus(string text, string colorHex)
    {
        StatusLabel.Text = text;
        try
        {
            StatusDot.Fill = new SolidColorBrush(ParseColor(colorHex));
        }
        catch
        {
        }
    }

    private void UpdateRegionLabel()
    {
        if (App.Config.Region is { } r)
            RegionLabel.Text = $"{r.X}, {r.Y} · {r.Width}×{r.Height}";
        else
            RegionLabel.Text = "未框选区域";
    }

    private void UpdateStats()
    {
        App.Config.RollDayIfNeeded();
        StatsLabel.Text = $"今日 {App.Config.TodayCount} 题 · 命中 {App.Config.TodayHit}";
    }

    private void HideAllOverlays()
    {
        _overlay?.Close();
        _overlay = null;
        _stealth?.Close();
        _stealth = null;
    }

    private void Post(Action action)
    {
        try
        {
            DispatcherQueue.TryEnqueue(() => action());
        }
        catch
        {
        }
    }

    private static Windows.UI.Color ParseColor(string hex)
    {
        hex = hex.TrimStart('#');
        if (hex.Length == 8)
        {
            return Windows.UI.Color.FromArgb(
                Convert.ToByte(hex[..2], 16), Convert.ToByte(hex[2..4], 16),
                Convert.ToByte(hex[4..6], 16), Convert.ToByte(hex[6..8], 16));
        }
        if (hex.Length == 6)
        {
            return Windows.UI.Color.FromArgb(255,
                Convert.ToByte(hex[..2], 16), Convert.ToByte(hex[2..4], 16), Convert.ToByte(hex[4..6], 16));
        }
        return Colors.Gray;
    }

    private void OnClosed(object sender, WindowEventArgs args)
    {
        ReleaseHotkeys();
        StopLoop();
        _requestCts?.Cancel();
        HideAllOverlays();
    }
}
