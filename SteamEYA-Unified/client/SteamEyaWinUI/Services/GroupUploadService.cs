using System.Collections.ObjectModel;
using System.Diagnostics;
using Microsoft.UI.Dispatching;
using SteamEyaWinUI.Localization;
using SteamEyaWinUI.Models;

namespace SteamEyaWinUI.Services;

/// <summary>
/// 群文件上传队列：串行分片上传（8MB/片），支持进度、速度、暂停/继续、取消。
/// 分片落盘在服务端，暂停后继续从下一片开始，不会重传已完成的分片。
/// </summary>
internal sealed class GroupUploadService
{
    public const long MaxFileBytes = 2L * 1024 * 1024 * 1024;

    private readonly DispatcherQueue _ui = DispatcherQueue.GetForCurrentThread();

    /// <summary>同时最多传两个，避免多个 2GB 文件一起抢带宽。</summary>
    private readonly SemaphoreSlim _slots = new(2);

    public ObservableCollection<GroupUploadItem> Items { get; } = [];

    /// <summary>某个文件上传完成（后台线程触发）。</summary>
    public event Action<GroupFileItem>? FileUploaded;

    public void Enqueue(string path)
    {
        var info = new FileInfo(path);
        if (!info.Exists)
        {
            return;
        }

        var item = new GroupUploadItem(info.FullName, info.Name, info.Length);
        item.SetStatus(Loc.T("GF_Upload_Queued"));
        Items.Add(item);
        _ = Task.Run(() => RunAsync(item));
    }

    public void TogglePause(GroupUploadItem item)
    {
        item.TogglePause();
        item.SetStatus(Loc.T(item.IsPaused ? "GF_Upload_Paused" : "GF_Upload_Uploading"));
    }

    /// <summary>取消上传并从列表移除；失败的任务也走这里清理。</summary>
    public void Dismiss(GroupUploadItem item)
    {
        try
        {
            item.Cts.Cancel();
            item.Gate.Set();
        }
        catch (Exception)
        {
            // 取消链路已释放，忽略。
        }

        Items.Remove(item);
    }

    private async Task RunAsync(GroupUploadItem item)
    {
        var acquired = false;
        try
        {
            await _slots.WaitAsync(item.Cts.Token);
            acquired = true;
            Post(() => item.SetStatus(Loc.T("GF_Upload_Preparing")));

            var init = await GroupFileService.InitAsync(item.FileName, item.Size, item.Cts.Token);
            if (string.IsNullOrWhiteSpace(init.UploadId) || init.ChunkSize <= 0)
            {
                throw new InvalidOperationException(Loc.T("GF_Upload_Failed_Init"));
            }

            item.UploadId = init.UploadId;
            item.ChunkSize = init.ChunkSize;

            var buffer = new byte[item.ChunkSize];
            await using var stream = new FileStream(
                item.FilePath, FileMode.Open, FileAccess.Read, FileShare.Read,
                1024 * 1024, FileOptions.Asynchronous | FileOptions.SequentialScan);

            Post(() => item.SetStatus(Loc.T("GF_Upload_Uploading")));

            var watch = Stopwatch.StartNew();
            var lastMark = TimeSpan.Zero;
            var lastBytes = 0L;

            while (true)
            {
                item.Gate.Wait(item.Cts.Token);
                item.Cts.Token.ThrowIfCancellationRequested();

                var read = await stream.ReadAsync(buffer.AsMemory(0, item.ChunkSize), item.Cts.Token);
                if (read <= 0)
                {
                    break;
                }

                await GroupFileService.UploadChunkAsync(
                    item.UploadId, item.NextChunk, buffer, read, item.Cts.Token);

                item.NextChunk++;
                item.SentBytes += read;

                var elapsed = watch.Elapsed;
                var progress = item.Size > 0 ? (double)item.SentBytes / item.Size : 0;
                var percent = progress.ToString("P0");
                var speed = "";
                if ((elapsed - lastMark).TotalMilliseconds >= 400)
                {
                    var bps = (item.SentBytes - lastBytes) / Math.Max(0.001, (elapsed - lastMark).TotalSeconds);
                    speed = GroupFileItem.FormatSize((long)bps) + "/s";
                    lastMark = elapsed;
                    lastBytes = item.SentBytes;
                }

                Post(() =>
                {
                    item.SetProgress(progress, percent);
                    if (speed.Length > 0)
                    {
                        item.SetSpeed(speed);
                    }
                });
            }

            var complete = await GroupFileService.CompleteAsync(item.UploadId, item.Cts.Token);
            Post(() =>
            {
                Items.Remove(item);
                if (complete.File is { } dto)
                {
                    FileUploaded?.Invoke(new GroupFileItem(dto));
                }
            });
        }
        catch (OperationCanceledException)
        {
            Post(() =>
            {
                if (Items.Contains(item))
                {
                    Items.Remove(item);
                }
            });
        }
        catch (Exception ex)
        {
            AppLog.Warn($"上传群文件失败：{ex.Message}");
            Post(() => item.SetStatus(Loc.Tf("GF_Upload_Failed_Format", ex.Message)));
        }
        finally
        {
            if (acquired)
            {
                _slots.Release();
            }
        }
    }

    private void Post(Action action) => _ui.TryEnqueue(() => action());
}
