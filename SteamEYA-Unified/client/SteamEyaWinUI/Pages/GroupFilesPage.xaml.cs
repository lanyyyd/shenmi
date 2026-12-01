using System.Collections.ObjectModel;
using System.ComponentModel;
using Microsoft.UI.Dispatching;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using SteamEyaWinUI.Localization;
using SteamEyaWinUI.Models;
using SteamEyaWinUI.Services;
using Windows.ApplicationModel.DataTransfer;
using Windows.Storage;
using Windows.Storage.Pickers;

namespace SteamEyaWinUI.Pages;

/// <summary>
/// 群文件：群聊大厅的共享文件区。列表 / 搜索 / 拖拽上传 / 分片进度 / 下载走百宝箱队列。
/// </summary>
public sealed partial class GroupFilesPage : Page, INotifyPropertyChanged
{
    private const int PageSize = 200;

    private readonly DispatcherQueue _ui = DispatcherQueue.GetForCurrentThread();
    private readonly GroupUploadService _uploads = new();
    private readonly ObservableCollection<GroupFileItem> _visible = [];
    private readonly List<GroupFileItem> _all = [];

    private DispatcherQueueTimer? _searchTimer;
    private string _query = string.Empty;
    private int _offset;
    private bool _hasMore;
    private bool _loading;

    public GroupFilesPage()
    {
        InitializeComponent();
        FileList.ItemsSource = _visible;
        _uploads.FileUploaded += OnFileUploaded;
        _uploads.Items.CollectionChanged += (_, _) => UpdateUploadPanel();
        Loc.LanguageChanged += OnLanguageChanged;
    }

    internal LocalizedStrings Strings => Loc.Strings;

    public ObservableCollection<GroupUploadItem> Uploads => _uploads.Items;

    public event PropertyChangedEventHandler? PropertyChanged;

    private void OnPageLoaded(object sender, RoutedEventArgs e)
    {
        _ = RefreshAsync(reset: true);
    }

    private void OnLanguageChanged()
    {
        _ui.TryEnqueue(() =>
        {
            PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(Strings)));
            foreach (var item in _all)
            {
                item.RefreshLocalizedText();
            }

            UpdateHeader();
            ApplyFilter();
            UpdateUploadPanel();
        });
    }

    // ---------------- 列表 ----------------

    private async Task RefreshAsync(bool reset)
    {
        if (_loading)
        {
            return;
        }

        _loading = true;
        LoadingRing.IsActive = true;
        LoadingRing.Visibility = Visibility.Visible;
        EmptyPanel.Visibility = Visibility.Collapsed;
        RefreshButton.IsEnabled = false;

        try
        {
            if (reset)
            {
                _offset = 0;
                _all.Clear();
            }

            var response = await GroupFileService.ListAsync(_query, _offset, PageSize);
            foreach (var dto in response.Files ?? [])
            {
                _all.Add(new GroupFileItem(dto));
            }

            _offset = response.NextOffset;
            _hasMore = response.HasMore;
            ApplyFilter();
            UpdateHeader();
        }
        catch (Exception ex)
        {
            AppLog.Warn($"加载群文件失败：{ex.Message}");
            AppState.ShowStatus(Loc.Tf("GF_Load_Failed_Format", ex.Message), InfoBarSeverity.Error);
            ApplyFilter();
            UpdateHeader();
        }
        finally
        {
            _loading = false;
            LoadingRing.IsActive = false;
            LoadingRing.Visibility = Visibility.Collapsed;
            RefreshButton.IsEnabled = true;
        }
    }

    private void ApplyFilter()
    {
        IEnumerable<GroupFileItem> query = _all;
        if (!string.IsNullOrWhiteSpace(_query))
        {
            query = query.Where(item =>
                item.Name.Contains(_query, StringComparison.OrdinalIgnoreCase) ||
                item.UploaderName.Contains(_query, StringComparison.OrdinalIgnoreCase));
        }

        _visible.Clear();
        foreach (var item in query)
        {
            _visible.Add(item);
        }

        EmptyPanel.Visibility = _visible.Count == 0 ? Visibility.Visible : Visibility.Collapsed;
        EmptyText.Text = _all.Count == 0 ? Loc.T("GF_Empty") : Loc.T("GF_Empty_NoMatch");

        // 搜索时按当前关键词重新拉取，分页按钮只在无关键词时出现。
        LoadMoreButton.Visibility = _hasMore && string.IsNullOrWhiteSpace(_query)
            ? Visibility.Visible
            : Visibility.Collapsed;
    }

    private void UpdateHeader()
    {
        SubtitleText.Text = Loc.Tf("GF_Subtitle_Format", _all.Count);
    }

    private void UpdateUploadPanel()
    {
        UploadPanel.Visibility = Uploads.Count > 0 ? Visibility.Visible : Visibility.Collapsed;
    }

    private void RefreshClick(object sender, RoutedEventArgs e) => _ = RefreshAsync(reset: true);

    private void LoadMoreClick(object sender, RoutedEventArgs e) => _ = RefreshAsync(reset: false);

    private void SearchTextChanged(object sender, TextChangedEventArgs e)
    {
        _query = SearchBox.Text?.Trim() ?? string.Empty;

        if (_searchTimer is null)
        {
            _searchTimer = _ui.CreateTimer();
            _searchTimer.Interval = TimeSpan.FromMilliseconds(350);
            _searchTimer.IsRepeating = false;
            _searchTimer.Tick += (_, _) => _ = RefreshAsync(reset: true);
        }

        _searchTimer.Stop();
        _searchTimer.Start();
    }

    // ---------------- 上传 ----------------

    private async void UploadClick(object sender, RoutedEventArgs e)
    {
        try
        {
            var picker = new FileOpenPicker();
            WinRT.Interop.InitializeWithWindow.Initialize(picker, MainWindow.Hwnd);
            picker.FileTypeFilter.Add("*");
            var files = await picker.PickMultipleFilesAsync();
            await AddUploadsAsync(files);
        }
        catch (Exception ex)
        {
            AppLog.Warn($"选择群文件失败：{ex.Message}");
            AppState.ShowStatus(Loc.T("GF_Status_PickFailed"), InfoBarSeverity.Error);
        }
    }

    private async Task AddUploadsAsync(IEnumerable<StorageFile> files)
    {
        var added = 0;
        var skipped = 0;

        foreach (var file in files)
        {
            try
            {
                var properties = await file.GetBasicPropertiesAsync();
                if (properties.Size <= 0 || properties.Size > GroupUploadService.MaxFileBytes)
                {
                    skipped++;
                    continue;
                }

                _uploads.Enqueue(file.Path);
                added++;
            }
            catch (Exception ex)
            {
                AppLog.Warn($"读取待上传文件失败：{ex.Message}");
                skipped++;
            }
        }

        if (skipped > 0)
        {
            AppState.ShowStatus(
                Loc.Tf("GF_Status_UploadSkipped_Format", skipped), InfoBarSeverity.Warning);
        }
        else if (added > 0)
        {
            AppState.ShowStatus(
                Loc.Tf("GF_Status_UploadQueued_Format", added), InfoBarSeverity.Informational);
        }
    }

    private void PauseUploadClick(object sender, RoutedEventArgs e)
    {
        if ((sender as FrameworkElement)?.Tag is GroupUploadItem item)
        {
            _uploads.TogglePause(item);
        }
    }

    private void CancelUploadClick(object sender, RoutedEventArgs e)
    {
        if ((sender as FrameworkElement)?.Tag is GroupUploadItem item)
        {
            _uploads.Dismiss(item);
        }
    }

    private void OnFileUploaded(GroupFileItem file)
    {
        _ui.TryEnqueue(() =>
        {
            if (_all.All(existing => existing.Id != file.Id))
            {
                _all.Insert(0, file);
            }

            ApplyFilter();
            UpdateHeader();
            AppState.ShowStatus(
                Loc.Tf("GF_Status_Uploaded_Format", file.Name), InfoBarSeverity.Success);
        });
    }

    // ---------------- 拖拽 ----------------

    private void OnDragOver(object sender, DragEventArgs e)
    {
        if (!e.DataView.Contains(StandardDataFormats.StorageItems))
        {
            return;
        }

        e.AcceptedOperation = DataPackageOperation.Copy;
        e.DragUIOverride.Caption = Loc.T("GF_Drop_Caption");
        e.DragUIOverride.IsCaptionVisible = true;
        e.DragUIOverride.IsGlyphVisible = true;
    }

    private async void OnDrop(object sender, DragEventArgs e)
    {
        if (!e.DataView.Contains(StandardDataFormats.StorageItems))
        {
            return;
        }

        try
        {
            var items = await e.DataView.GetStorageItemsAsync();
            var files = items.OfType<StorageFile>().ToArray();
            if (files.Length > 0)
            {
                await AddUploadsAsync(files);
            }
        }
        catch (Exception ex)
        {
            AppLog.Warn($"拖拽上传群文件失败：{ex.Message}");
            AppState.ShowStatus(Loc.T("GF_Status_PickFailed"), InfoBarSeverity.Error);
        }
    }

    // ---------------- 下载 / 删除 ----------------

    private void DownloadClick(object sender, RoutedEventArgs e)
    {
        if ((sender as FrameworkElement)?.Tag is not GroupFileItem item ||
            string.IsNullOrWhiteSpace(item.Url))
        {
            return;
        }

        try
        {
            var settings = AppState.SettingsService.Load();
            var url = SessionState.BaseUrl.TrimEnd('/') + item.Url;
            var task = DownloadManager.Instance.Enqueue(
                url, DownloadPaths.ResolveDirectory(settings), settings.DownloadThreadCount);
            AppState.ShowStatus(
                Loc.Tf("GF_Status_DownloadAdded_Format", task.FileName), InfoBarSeverity.Success);
        }
        catch (Exception ex)
        {
            AppLog.Error("从群文件发起下载失败。", ex);
            AppState.ShowStatus(Loc.T("GF_Status_DownloadFailed"), InfoBarSeverity.Error);
        }
    }

    private async void DeleteClick(object sender, RoutedEventArgs e)
    {
        if ((sender as FrameworkElement)?.Tag is not GroupFileItem item)
        {
            return;
        }

        var dialog = new ContentDialog
        {
            Title = Loc.T("GF_Delete_Title"),
            Content = Loc.Tf("GF_Delete_Content_Format", item.Name),
            PrimaryButtonText = Loc.T("GF_Delete"),
            CloseButtonText = Loc.T("Common_Cancel"),
            DefaultButton = ContentDialogButton.Close,
            XamlRoot = XamlRoot
        };

        if (await dialog.ShowAsync() != ContentDialogResult.Primary)
        {
            return;
        }

        try
        {
            await GroupFileService.DeleteAsync(item.Id);
            _all.RemoveAll(existing => existing.Id == item.Id);
            ApplyFilter();
            UpdateHeader();
            AppState.ShowStatus(Loc.Tf("GF_Status_Deleted_Format", item.Name), InfoBarSeverity.Success);
        }
        catch (Exception ex)
        {
            AppLog.Warn($"删除群文件失败：{ex.Message}");
            AppState.ShowStatus(Loc.Tf("GF_Delete_Failed_Format", ex.Message), InfoBarSeverity.Error);
        }
    }
}
