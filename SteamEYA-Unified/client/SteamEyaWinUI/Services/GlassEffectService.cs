using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Media;
using Windows.UI;

namespace SteamEyaWinUI.Services;

/// <summary>
/// 轻量玻璃外观：用系统亚克力（AcrylicBrush）替换卡片画刷，再由 App.xaml 的卡片描边提供高光。
///
/// 相比逐卡片的 HLSL 折射，亚克力由系统合成器统一处理，滚动和多卡片场景开销低得多；
/// 关闭玻璃效果时走 <see cref="AcrylicBrush.AlwaysUseFallback"/>，直接显示半透明兜底色，
/// 不再采样背景。
/// </summary>
internal static class GlassEffectService
{
    private static AcrylicBrush? _brush;
    private static bool _installed;

    /// <summary>玻璃材质是否可用（画刷创建成功）。</summary>
    public static bool IsAvailable => _brush is not null;

    /// <summary>启动时调用一次：用亚克力画刷替换卡片画刷资源。</summary>
    public static void Install(AppSettings settings)
    {
        if (_installed)
        {
            return;
        }

        _installed = true;
        try
        {
            var brush = new AcrylicBrush
            {
                TintColor = Color.FromArgb(255, 255, 255, 255),
                TintOpacity = Math.Clamp(settings.GlassTintOpacity, 0, 1),
                TintLuminosityOpacity = 0.60,
                FallbackColor = FallbackColorFor(settings),
            };

            Application.Current.Resources["AuroraGlassBrush"] = brush;
            _brush = brush;
            AppLog.Info("轻量玻璃（亚克力）已挂载到卡片画刷。");
        }
        catch (Exception ex)
        {
            // 系统禁用透明效果 / 画刷创建失败：保持原 SolidColorBrush 半透明卡片。
            AppLog.Warn($"玻璃画刷初始化失败，回退普通卡片样式：{ex.Message}");
        }
    }

    /// <summary>把设置里的开关与玻璃浓度写到已挂载的画刷；未安装时为空操作。</summary>
    public static void Apply(AppSettings settings)
    {
        if (_brush is null)
        {
            return;
        }

        try
        {
            var dark = string.Equals(
                UiColorService.ResolveEffectiveTheme(settings.Theme, settings.UiColor),
                "Dark",
                StringComparison.OrdinalIgnoreCase);
            var enabled = settings.GlassEnabled && settings.GlassEffectEnabled;

            _brush.TintColor = dark
                ? Color.FromArgb(255, 36, 32, 52)
                : Color.FromArgb(255, 255, 255, 255);
            _brush.TintOpacity = Math.Clamp(settings.GlassTintOpacity, 0, 1);
            _brush.TintLuminosityOpacity = dark ? 0.35 : 0.45;
            _brush.FallbackColor = FallbackColorFor(settings);
            // 关闭时使用兜底纯色，避免继续采样背景，远程桌面/低配下更省。
            _brush.AlwaysUseFallback = !enabled;

            // 亚克力只模糊「底下已有的内容」，没有自定义背景时就垫一张极光光斑底图，
            // 否则模糊的是纯渐变，肉眼完全看不出玻璃。
            MainWindow.Instance?.ApplyGlassBackdrop(enabled, dark);
        }
        catch (Exception ex)
        {
            AppLog.Warn($"应用玻璃参数失败：{ex.Message}");
        }
    }

    /// <summary>玻璃不可用时的兜底色，贴近原来 AuroraGlassBrush 的深浅主题表现。</summary>
    private static Color FallbackColorFor(AppSettings settings)
    {
        var dark = string.Equals(
            UiColorService.ResolveEffectiveTheme(settings.Theme, settings.UiColor),
            "Dark",
            StringComparison.OrdinalIgnoreCase);
        return dark
            ? Color.FromArgb(40, 255, 255, 255)
            : Color.FromArgb(142, 255, 255, 255);
    }
}
