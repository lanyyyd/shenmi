using Microsoft.UI.Xaml;
using Windows.UI;
using WinUI.Composition.Hlsl;

namespace SteamEyaWinUI.Services;

/// <summary>
/// 把 WinUI.Composition.Hlsl 的 LiquidGlassBrush 挂到卡片画刷上。
///
/// 做法：启动时用玻璃画刷替换 Application 资源里的 AuroraGlassBrush（<see cref="CardBorderStyle"/> 唯一使用者），
/// 页面之后创建时自然拿到玻璃材质；运行期只改这个画刷实例的属性，不再替换资源字典，
/// 避免已有控件缓存了旧画刷导致开关不生效。
/// 任何一步失败都保留原有的 SolidColorBrush，界面退化为原来的半透明卡片。
/// </summary>
internal static class GlassEffectService
{
    /// <summary>与 CardBorderStyle 的 CornerRadius 保持一致，玻璃轮廓才会贴合卡片。</summary>
    private const double CardCornerRadius = 16;

    private static LiquidGlassBrush? _brush;
    private static bool _installed;

    /// <summary>玻璃材质是否可用（系统支持 Composition 效果且组件加载成功）。</summary>
    public static bool IsAvailable => _brush is not null;

    /// <summary>启动时调用一次：用玻璃画刷替换卡片画刷资源。</summary>
    public static void Install(AppSettings settings)
    {
        if (_installed)
        {
            return;
        }

        _installed = true;
        try
        {
            var resources = Application.Current.Resources;
            var brush = new LiquidGlassBrush
            {
                CornerRadius = CardCornerRadius,
                MagnificationStrength = 0,
                FallbackColor = FallbackColorFor(settings),
            };

            resources["AuroraGlassBrush"] = brush;
            _brush = brush;
            AppLog.Info("液体玻璃材质已挂载到卡片画刷。");
        }
        catch (Exception ex)
        {
            // 组件缺失 / 系统不支持 Composition 效果：保持原 SolidColorBrush，不影响启动。
            AppLog.Warn($"液体玻璃初始化失败，回退普通卡片样式：{ex.Message}");
        }
    }

    /// <summary>把设置里的开关、材质与光学参数写到已挂载的画刷；未安装时为空操作。</summary>
    public static void Apply(AppSettings settings, double? rasterizationScale = null)
    {
        if (_brush is null)
        {
            return;
        }

        try
        {
            var frosted = string.Equals(settings.GlassMaterial, "Frosted", StringComparison.OrdinalIgnoreCase);
            _brush.IsEnabled = settings.GlassEnabled && settings.GlassEffectEnabled;
            _brush.FallbackColor = FallbackColorFor(settings);
            _brush.CornerRadius = CardCornerRadius;
            _brush.BlurRadius = Math.Clamp(settings.GlassBlurRadius, 0, 64);
            // 磨砂：保留背景模糊，但关掉折射/色散/放大，画面不产生形变。
            _brush.RefractionStrength = frosted
                ? 0
                : Math.Clamp(settings.GlassRefractionStrength, 0, 128);
            _brush.DispersionStrength = frosted
                ? 0
                : Math.Clamp(settings.GlassDispersionStrength, 0, 16);
            _brush.MagnificationStrength = 0;
            _brush.TintOpacity = Math.Clamp(settings.GlassTintOpacity, 0, 1);

            var scale = rasterizationScale ?? CurrentRasterizationScale();
            if (scale is > 0)
            {
                // 高 DPI 下不按物理像素采样：玻璃本身是模糊的，按 1x 渲染能大幅减少
                // 每张卡片的 backdrop 采样开销，滚动/拖动明显更稳，肉眼几乎看不出差异。
                _brush.RasterizationScale = Math.Clamp(Math.Min(scale.Value, 1.0), 0.01, 1.0);
            }
        }
        catch (Exception ex)
        {
            AppLog.Warn($"应用液体玻璃参数失败：{ex.Message}");
        }
    }

    /// <summary>窗口就绪 / DPI 变化后刷新栅格化比例（自定义画刷不会自动跟随 XamlRoot）。</summary>
    public static void UpdateRasterizationScale(double scale)
    {
        Apply(AppState.SettingsService.Load(), scale);
    }

    private static double? CurrentRasterizationScale()
    {
        try
        {
            return MainWindow.Instance?.Content is FrameworkElement root
                ? root.XamlRoot?.RasterizationScale
                : null;
        }
        catch
        {
            return null;
        }
    }

    /// <summary>玻璃不可用时的兜底色，尽量贴近原来 AuroraGlassBrush 的深浅主题表现。</summary>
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
