using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using Windows.Foundation;
using Windows.UI.ViewManagement;

namespace SteamEyaWinUI.Services;

/// <summary>
/// 轻量动画助手：只改动 Opacity / 位移 / 缩放，不触碰布局属性，
/// 不阻塞输入；系统关闭「动画效果」时自动退化为瞬时切换。
/// </summary>
internal static class Motion
{
    private static UISettings? s_uiSettings;

    /// <summary>系统是否允许动画（设置 → 辅助功能 → 视觉效果 → 动画效果）。</summary>
    public static bool AnimationsEnabled
    {
        get
        {
            try
            {
                s_uiSettings ??= new UISettings();
                return s_uiSettings.AnimationsEnabled;
            }
            catch
            {
                return true;
            }
        }
    }

    /// <summary>元素淡入，同时从 offset 位置滑回原位。</summary>
    public static Task FadeSlideInAsync(
        FrameworkElement element,
        double offsetX = 0,
        double offsetY = 0,
        int durationMs = 320,
        int delayMs = 0)
    {
        if (!AnimationsEnabled)
        {
            element.Opacity = 1;
            ResetTransform(element);
            return Task.CompletedTask;
        }

        var transform = EnsureTransform(element);
        element.Opacity = 0;
        transform.TranslateX = offsetX;
        transform.TranslateY = offsetY;

        var duration = new Duration(TimeSpan.FromMilliseconds(durationMs));
        var begin = TimeSpan.FromMilliseconds(delayMs);
        var ease = new CubicEase { EasingMode = EasingMode.EaseOut };

        var storyboard = new Storyboard();
        storyboard.Children.Add(CreateDoubleAnimation(element, "Opacity", 0, 1, duration, begin, ease));
        if (offsetX != 0)
        {
            storyboard.Children.Add(CreateTransformAnimation(element, "TranslateX", offsetX, 0, duration, begin, ease));
        }
        if (offsetY != 0)
        {
            storyboard.Children.Add(CreateTransformAnimation(element, "TranslateY", offsetY, 0, duration, begin, ease));
        }

        return RunAsync(storyboard, delayMs + durationMs, () =>
        {
            element.Opacity = 1;
            transform.TranslateX = 0;
            transform.TranslateY = 0;
        });
    }

    /// <summary>整块淡入（主界面首次出现时使用）。</summary>
    public static Task FadeInAsync(FrameworkElement element, int durationMs = 300)
    {
        if (!AnimationsEnabled)
        {
            element.Opacity = 1;
            return Task.CompletedTask;
        }

        var storyboard = new Storyboard();
        storyboard.Children.Add(CreateDoubleAnimation(
            element,
            "Opacity",
            0,
            1,
            new Duration(TimeSpan.FromMilliseconds(durationMs)),
            TimeSpan.Zero,
            new CubicEase { EasingMode = EasingMode.EaseOut }));

        return RunAsync(storyboard, durationMs, () => element.Opacity = 1);
    }

    /// <summary>轻微缩小并淡出（登录成功后的卡片退场）。</summary>
    public static Task FadeScaleOutAsync(FrameworkElement element, double toScale = 0.97, int durationMs = 200)
    {
        if (!AnimationsEnabled)
        {
            return Task.CompletedTask;
        }

        element.RenderTransformOrigin = new Point(0.5, 0.5);
        EnsureTransform(element);

        var duration = new Duration(TimeSpan.FromMilliseconds(durationMs));
        var ease = new CubicEase { EasingMode = EasingMode.EaseIn };

        var storyboard = new Storyboard();
        storyboard.Children.Add(CreateDoubleAnimation(element, "Opacity", 1, 0, duration, TimeSpan.Zero, ease));
        storyboard.Children.Add(CreateTransformAnimation(element, "ScaleX", 1, toScale, duration, TimeSpan.Zero, ease));
        storyboard.Children.Add(CreateTransformAnimation(element, "ScaleY", 1, toScale, duration, TimeSpan.Zero, ease));

        return RunAsync(storyboard, durationMs, () =>
        {
            element.Opacity = 0;
            if (element.RenderTransform is CompositeTransform transform)
            {
                transform.ScaleX = toScale;
                transform.ScaleY = toScale;
            }
        });
    }

    /// <summary>横向平移到指定位置（导航项图标悬停时微移 2px）。</summary>
    public static void ShiftX(FrameworkElement? element, double toX, int durationMs = 140)
    {
        if (element is null)
        {
            return;
        }

        if (!AnimationsEnabled)
        {
            ResetTransform(element);
            return;
        }

        // 确保存在 RenderTransform；动画只写 To，连续 enter/exit 时从当前值接续，避免跳变。
        EnsureTransform(element);

        var animation = new DoubleAnimation
        {
            To = toX,
            Duration = new Duration(TimeSpan.FromMilliseconds(durationMs)),
            EasingFunction = new CubicEase { EasingMode = EasingMode.EaseOut }
        };
        Storyboard.SetTarget(animation, element);
        Storyboard.SetTargetProperty(animation, "(UIElement.RenderTransform).(CompositeTransform.TranslateX)");

        var storyboard = new Storyboard();
        storyboard.Children.Add(animation);
        storyboard.Begin();
    }

    /// <summary>轻微放大回弹，作为选中导航项的即时反馈。</summary>
    public static void Pulse(FrameworkElement? element, int durationMs = 160)
    {
        if (element is null || !AnimationsEnabled)
        {
            return;
        }

        element.RenderTransformOrigin = new Point(0.5, 0.5);
        var transform = EnsureTransform(element);
        transform.ScaleX = 1;
        transform.ScaleY = 1;

        var duration = new Duration(TimeSpan.FromMilliseconds(durationMs));
        var ease = new CubicEase { EasingMode = EasingMode.EaseOut };

        var storyboard = new Storyboard();
        storyboard.Children.Add(CreateTransformAnimation(element, "ScaleX", 0.88, 1, duration, TimeSpan.Zero, ease));
        storyboard.Children.Add(CreateTransformAnimation(element, "ScaleY", 0.88, 1, duration, TimeSpan.Zero, ease));
        storyboard.Begin();
    }

    private static CompositeTransform EnsureTransform(FrameworkElement element)
    {
        if (element.RenderTransform is CompositeTransform existing)
        {
            return existing;
        }

        var transform = new CompositeTransform();
        element.RenderTransform = transform;
        return transform;
    }

    private static void ResetTransform(FrameworkElement element)
    {
        if (element.RenderTransform is CompositeTransform transform)
        {
            transform.TranslateX = 0;
            transform.TranslateY = 0;
            transform.ScaleX = 1;
            transform.ScaleY = 1;
        }
    }

    private static DoubleAnimation CreateAnimation(
        double from,
        double to,
        Duration duration,
        TimeSpan beginTime,
        EasingFunctionBase ease) =>
        new()
        {
            From = from,
            To = to,
            Duration = duration,
            BeginTime = beginTime,
            EasingFunction = ease
        };

    private static DoubleAnimation CreateDoubleAnimation(
        DependencyObject target,
        string property,
        double from,
        double to,
        Duration duration,
        TimeSpan beginTime,
        EasingFunctionBase ease)
    {
        var animation = CreateAnimation(from, to, duration, beginTime, ease);
        Storyboard.SetTarget(animation, target);
        Storyboard.SetTargetProperty(animation, property);
        return animation;
    }

    private static DoubleAnimation CreateTransformAnimation(
        DependencyObject target,
        string transformProperty,
        double from,
        double to,
        Duration duration,
        TimeSpan beginTime,
        EasingFunctionBase ease)
    {
        var animation = CreateAnimation(from, to, duration, beginTime, ease);
        Storyboard.SetTarget(animation, target);
        Storyboard.SetTargetProperty(animation, $"(UIElement.RenderTransform).(CompositeTransform.{transformProperty})");
        return animation;
    }

    private static async Task RunAsync(Storyboard storyboard, int totalMs, Action onCompleted)
    {
        var completed = new TaskCompletionSource();
        storyboard.Completed += (_, _) => completed.TrySetResult();
        storyboard.Begin();

        // 元素不在可视树等极端情况下 Completed 不触发，用超时兜底，避免登录流程被卡住。
        await Task.WhenAny(completed.Task, Task.Delay(totalMs + 150));
        onCompleted();
    }
}
