using System.Diagnostics;
using System.Net.Http;
using System.Text.Json;

namespace SteamEyaWinUI.Services;

/// <summary>
/// 离线/局域网模式：拉起本机统一网关（Go 版，复用同一套后端代码），数据落在非 C 盘目录。
/// 打包时把网关放在 &lt;AppDir&gt;\gateway\ 下（steameya-gateway.exe）；
/// HTTP 监听 8898、UDP 发现 8899，与云游戏引擎的 127.0.0.1:6971 互不冲突。
/// </summary>
internal static class GatewayLauncher
{
    private static readonly HttpClient HttpClient = new() { Timeout = TimeSpan.FromSeconds(2) };
    private static Process? _process;

    public static bool IsRunning => _process is { HasExited: false };

    /// <summary>离线数据目录：优先软件所在盘；若在 C 盘则改用其他可用盘。</summary>
    public static string DataDirectory { get; } = ResolveDataDirectory();

    private static string ResolveDataDirectory()
    {
        var baseDir = AppContext.BaseDirectory;
        var root = Path.GetPathRoot(baseDir) ?? "C:\\";
        if (!root.StartsWith("C", StringComparison.OrdinalIgnoreCase))
        {
            return Path.Combine(baseDir, "data");
        }
        // 软件装在 C 盘：改用其它可用盘符，避免离线聊天数据落在 C 盘
        for (var c = 'D'; c <= 'Z'; c++)
        {
            var candidate = $"{c}:\\";
            if (Directory.Exists(candidate))
            {
                return Path.Combine(candidate, "SteamEYA", "data");
            }
        }
        return Path.Combine(baseDir, "data");
    }

    /// <summary>启动本地网关并等待就绪；返回是否启动成功。</summary>
    public static async Task<bool> EnsureStartedAsync(string deviceName, CancellationToken ct = default)
    {
        if (IsRunning)
        {
            return true;
        }

        // 局域网模式每台机器都要被对端连入，先确保防火墙放行 8898/8899；
        // 已经放行过会直接跳过，失败也不阻断启动（用户仍可手动关防火墙或加规则）。
        await FirewallService.EnsureRulesAsync();

        Directory.CreateDirectory(DataDirectory);
        var gatewayDir = Path.Combine(AppContext.BaseDirectory, "gateway");
        var exe = Path.Combine(gatewayDir, "steameya-gateway.exe");
        var script = Path.Combine(gatewayDir, "run_local.py");

        var psi = new ProcessStartInfo
        {
            UseShellExecute = false,
            CreateNoWindow = true,
        };
        if (File.Exists(exe))
        {
            // Go 版网关：监听地址用 -addr 指定，离线/本地登录开关走环境变量。
            psi.FileName = exe;
            psi.Arguments = "-addr :8898";
        }
        else if (File.Exists(script))
        {
            psi.FileName = "python";
            psi.Arguments = $"\"{script}\" --local --port 8898";
        }
        else
        {
            // 开发期：直接用仓库里的 server/gateway_main.py
            var devScript = Path.GetFullPath(Path.Combine(AppContext.BaseDirectory, "..", "..", "..", "..", "server", "gateway_main.py"));
            if (!File.Exists(devScript))
            {
                return false;
            }
            psi.FileName = "python";
            psi.Arguments = $"\"{devScript}\" --local --port 8898";
        }

        psi.Environment["EYA_DATA_DIR"] = DataDirectory;
        psi.Environment["EYA_INSTALL_ID"] = SessionState.InstallId;
        psi.Environment["EYA_DEVICE_NAME"] = deviceName;
        // Go 网关不再接受 --local，用环境变量开启离线模式与本地登录。
        psi.Environment["EYA_LAN_MODE"] = "1";
        psi.Environment["EYA_ALLOW_LOCAL_AUTH"] = "1";
        psi.Environment["EYA_LAN_PORT"] = "8898";
        // 显式开启局域网发现：离线模式本就默认开启；在线模式下由聊天室的“局域网互传”按需拉起本机网关，
        // 让“在线/离线都能局域网互传”在客户端侧也成立。
        psi.Environment["EYA_LAN_DISCOVERY"] = "1";
        // 聊天前端目录：优先 <AppDir>\web，其次 <AppDir>\gateway\web
        var webDir = Path.Combine(AppContext.BaseDirectory, "web");
        if (!Directory.Exists(webDir))
        {
            webDir = Path.Combine(gatewayDir, "web");
        }
        if (Directory.Exists(webDir))
        {
            psi.Environment["EYA_WEB_DIR"] = webDir;
        }

        try
        {
            _process = Process.Start(psi);
        }
        catch
        {
            return false;
        }
        if (_process is null)
        {
            return false;
        }
        ChildProcessJob.Assign(_process);

        for (var i = 0; i < 30; i++)
        {
            ct.ThrowIfCancellationRequested();
            await Task.Delay(500, ct);
            if (await HealthAsync(ct))
            {
                return true;
            }
            if (_process.HasExited)
            {
                return false;
            }
        }
        return false;
    }

    public static void Stop()
    {
        try
        {
            if (_process is { HasExited: false })
            {
                _process.Kill(entireProcessTree: true);
                _process.WaitForExit(3000);
            }
        }
        catch
        {
            // 忽略
        }
        finally
        {
            _process = null;
        }
    }

    private static async Task<bool> HealthAsync(CancellationToken ct)
    {
        try
        {
            using var resp = await HttpClient.GetAsync(SessionState.LocalGatewayUrl + "/health", ct);
            return resp.IsSuccessStatusCode;
        }
        catch
        {
            return false;
        }
    }
}