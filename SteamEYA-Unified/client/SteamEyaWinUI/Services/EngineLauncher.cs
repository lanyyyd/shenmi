using System.Diagnostics;
using System.Net.Http;
using System.Text;
using System.Text.Json;

namespace SteamEyaWinUI.Services;

/// <summary>
/// 云游戏引擎（Selenium 本地服务）启动器。
/// 打包后放在 &lt;AppDir&gt;\engine\steameya-engine.exe；数据目录尽量放在非 C 盘。
/// </summary>
internal static class EngineLauncher
{
    private static readonly HttpClient HttpClient = new() { Timeout = TimeSpan.FromSeconds(2) };
    /// <summary>清理残留进程要调 PowerShell 枚举命令行，耗时可能超过 2 秒。</summary>
    private static readonly HttpClient CleanupClient = new() { Timeout = TimeSpan.FromSeconds(60) };
    private static Process? _process;

    /// <summary>引擎监听端口。</summary>
    private const int EnginePort = 6971;

    /// <summary>云游戏引擎可能使用过的进程名（Python 版 / Go 版）。</summary>
    private static readonly string[] EngineProcessNames = ["steameya-engine", "steameya-engine-go", "engine-go"];

    public static string DataDirectory { get; } = ResolveDataDirectory();

    private static string ResolveDataDirectory()
    {
        var baseDir = AppContext.BaseDirectory;
        var root = Path.GetPathRoot(baseDir) ?? "C:\\";
        if (!root.StartsWith("C", StringComparison.OrdinalIgnoreCase))
        {
            return Path.Combine(baseDir, "engine", "data");
        }
        for (var c = 'D'; c <= 'Z'; c++)
        {
            var candidate = $"{c}:\\";
            if (Directory.Exists(candidate))
            {
                return Path.Combine(candidate, "SteamEYA", "engine-data");
            }
        }
        return Path.Combine(baseDir, "engine", "data");
    }

    /// <summary>确保引擎服务在运行；已运行或启动成功返回 true。</summary>
    public static async Task<bool> EnsureStartedAsync(CancellationToken ct = default)
    {
        var engineDir = Path.Combine(AppContext.BaseDirectory, "engine");
        var exe = Path.Combine(engineDir, "steameya-engine.exe");
        var script = Path.Combine(engineDir, "local_service.py");

        // 只认「本次 App 拉起的引擎」。旧版本/手动测试留下的引擎即使健康，
        // 也可能是旧二进制，直接结束掉，避免新功能一直不生效。
        if (_process is { HasExited: false })
        {
            if (await HealthAsync(ct))
            {
                return true;
            }
            try
            {
                _process.Kill(entireProcessTree: true);
                _process.WaitForExit(2000);
            }
            catch
            {
                // 已自行退出
            }
        }
        KillExternalEngines();
        // 旧版（尤其是 PyInstaller onefile）被结束后，派生的子进程可能还占着 6971 端口。
        // 必须等端口真正释放：否则 Health 会命中旧引擎并直接返回 true，新版引擎根本没起来，
        // 表现为「旧版更新后必须重启电脑才能上号」。
        for (var i = 0; i < 12 && await HealthAsync(ct); i++)
        {
            await Task.Delay(250, ct);
        }
        if (await HealthAsync(ct))
        {
            var killed = await KillPortOwnersAsync(EnginePort);
            AppLog.Warn($"云游戏引擎端口 {EnginePort} 仍被占用，已尝试结束 {killed} 个占用进程");
            for (var i = 0; i < 12 && await HealthAsync(ct); i++)
            {
                await Task.Delay(250, ct);
            }
        }
        if (await HealthAsync(ct))
        {
            // 端口仍被占用（通常是没权限结束的进程），交给系统报错，不再重复启动。
            return true;
        }

        var psi = new ProcessStartInfo { UseShellExecute = false, CreateNoWindow = true };
        if (File.Exists(exe))
        {
            psi.FileName = exe;
            psi.Arguments = "--port 6971";
        }
        else if (File.Exists(script))
        {
            psi.FileName = "python";
            psi.Arguments = $"\"{script}\" --port 6971";
        }
        else
        {
            var devScript = Path.GetFullPath(Path.Combine(AppContext.BaseDirectory, "..", "..", "..", "..", "engine", "local_service.py"));
            if (!File.Exists(devScript))
            {
                return false;
            }
            psi.FileName = "python";
            psi.Arguments = $"\"{devScript}\" --port 6971";
        }

        Directory.CreateDirectory(DataDirectory);
        psi.Environment["EYA_ENGINE_DATA"] = DataDirectory;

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

        for (var i = 0; i < 20; i++)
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

    /// <summary>
    /// 结束残留的云游戏引擎进程。
    ///
    /// 不能只按 exe 路径判断：PyInstaller onefile 会派生一个运行在 %TEMP%\_MEIxxxx 下的同名子进程，
    /// 它的 MainModule 路径和安装目录对不上，但正是它占着 6971 端口。旧版本（换 Go 引擎之前）
    /// 在软件内更新后残留的就是这种进程，导致新版引擎起不来、必须重启电脑。
    /// 这里按进程名统一清理（这些名字都属于本软件，不会误伤其他程序）。
    /// </summary>
    private static void KillExternalEngines()
    {
        foreach (var name in EngineProcessNames)
        {
            Process[] list;
            try
            {
                list = Process.GetProcessesByName(name);
            }
            catch
            {
                continue;
            }

            foreach (var process in list)
            {
                try
                {
                    if (_process is not null && process.Id == _process.Id)
                    {
                        continue;
                    }
                    var fileName = TryGetFileName(process);
                    AppLog.Info($"结束残留的云游戏引擎进程：name={name} pid={process.Id} path={fileName}");
                    process.Kill(entireProcessTree: true);
                    process.WaitForExit(2000);
                }
                catch
                {
                    // 单个进程没权限就算了，继续处理下一个
                }
                finally
                {
                    process.Dispose();
                }
            }
        }
    }

    private static string TryGetFileName(Process process)
    {
        try
        {
            return process.MainModule?.FileName ?? "";
        }
        catch
        {
            return "";
        }
    }

    /// <summary>结束监听指定端口的进程（兜底：旧引擎可能不是上面对应的进程名）。</summary>
    private static async Task<int> KillPortOwnersAsync(int port)
    {
        try
        {
            var psi = new ProcessStartInfo("netstat", "-ano")
            {
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
            };
            using var netstat = Process.Start(psi);
            if (netstat is null)
            {
                return 0;
            }

            var output = await netstat.StandardOutput.ReadToEndAsync();
            await netstat.WaitForExitAsync();

            var marker = $":{port}";
            var self = Environment.ProcessId;
            var pids = new HashSet<int>();
            foreach (var raw in output.Split('\n'))
            {
                var line = raw.Trim();
                if (!line.Contains(marker) || !line.Contains("LISTENING", StringComparison.OrdinalIgnoreCase))
                {
                    continue;
                }
                var parts = line.Split(' ', StringSplitOptions.RemoveEmptyEntries);
                if (parts.Length < 5 || !int.TryParse(parts[^1], out var pid) || pid <= 0 || pid == self)
                {
                    continue;
                }
                pids.Add(pid);
            }

            var killed = 0;
            foreach (var pid in pids)
            {
                try
                {
                    using var target = Process.GetProcessById(pid);
                    AppLog.Warn($"结束占用云游戏引擎端口 {port} 的进程：pid={pid} path={TryGetFileName(target)}");
                    target.Kill(entireProcessTree: true);
                    target.WaitForExit(2000);
                    killed++;
                }
                catch
                {
                    // 没权限/已退出，忽略
                }
            }
            return killed;
        }
        catch
        {
            return 0;
        }
    }

    /// <summary>关闭本机引擎进程（含 PyInstaller onefile 派生出的子进程与驱动）。应用退出时调用。</summary>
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
            // 忽略：进程可能已自行退出
        }
        finally
        {
            _process = null;
        }
    }

    /// <summary>结束残留的云游戏浏览器进程，返回清理数量。</summary>
    public static async Task<int> CleanupBrowsersAsync(CancellationToken ct = default)
    {
        if (!await EnsureStartedAsync(ct))
        {
            throw new InvalidOperationException("云游戏引擎未启动");
        }
        using var content = new StringContent("{\"all\":true}", Encoding.UTF8, "application/json");
        using var resp = await CleanupClient.PostAsync(
            SessionState.EngineUrl + "/engine/browser/cleanup", content, ct);
        resp.EnsureSuccessStatusCode();
        using var doc = JsonDocument.Parse(await resp.Content.ReadAsStringAsync(ct));
        return doc.RootElement.TryGetProperty("killed", out var killed)
               && killed.TryGetInt32(out var count) ? count : 0;
    }

    private static async Task<bool> HealthAsync(CancellationToken ct)
    {
        try
        {
            using var resp = await HttpClient.GetAsync(SessionState.EngineUrl + "/engine/health", ct);
            return resp.IsSuccessStatusCode;
        }
        catch
        {
            return false;
        }
    }
}