using System.Collections.ObjectModel;
using System.Diagnostics;
using System.IO.Compression;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.RegularExpressions;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Controls.Primitives;
using Microsoft.UI.Xaml.Input;
using Windows.ApplicationModel.DataTransfer;
using Windows.Storage;
using Windows.Storage.Pickers;
using SteamEyaWinUI.Models;
using SteamEyaWinUI.Services;

namespace SteamEyaWinUI.Pages;

/// <summary>云存档页：备份/还原植物大战僵尸（含杂交版新版）与我的世界存档，并支持共享。</summary>
public sealed partial class CloudSavePage : Page
{
    // 植物大战僵尸存档目录（自动备份与还原的目标）。
    private const string PvzSaveDir = @"C:\ProgramData\PopCap Games\PlantsVsZombies\pvzHE\yourdata";

    // 植物大战僵尸杂交版新版（Godot 内核）：存档在用户 AppData 下的 Godot 用户数据目录。
    private static readonly string PvzHybridSaveDir = Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData),
        "Godot", "app_userdata", "植物大战僵尸杂交版", "Csharp");

    private readonly CloudSaveService _service = new();
    private readonly ObservableCollection<CloudSaveItem> _mySaves = [];
    private readonly ObservableCollection<CloudSaveGroup> _myGroups = [];
    private readonly ObservableCollection<CloudSaveItem> _sharedSaves = [];

    private static readonly (string Key, string Name)[] BuiltinGames =
    [
        ("pvz", "植物大战僵尸"),
        ("pvzhybrid", "植物大战僵尸杂交版新版"),
        ("minecraft", "我的世界")
    ];

    private string _game = "pvz";

    /// <summary>用户自定义的游戏（名字来自服务端目录，存档目录只存本机）。</summary>
    private List<CustomSaveGame> _customGames = [];

    /// <summary>服务端下发的自定义游戏（别人加过且已上传过的），带创建者填的存档目录。</summary>
    private List<CloudSaveGameDto> _remoteGames = [];

    /// <summary>重建下拉框期间屏蔽 SelectionChanged，避免清空时触发一次无用加载。</summary>
    private bool _rebuildingGames;

    public CloudSavePage()
    {
        InitializeComponent();
        MyList.ItemsSource = _mySaves;
        MyGroupedList.ItemsSource = _myGroups;
        SharedList.ItemsSource = _sharedSaves;
        BuildGameCombo();
        UpdateAutoBackupState();

        Loaded += async (_, _) =>
        {
            await LoadRemoteGamesAsync();
            await ReloadAsync();
        };
    }

    /// <summary>拉服务端已公开的自定义游戏，补进下拉框（别人传过存档的也能直接用）。</summary>
    private async Task LoadRemoteGamesAsync()
    {
        try
        {
            var dto = await _service.GamesAsync();
            if (dto.Ok && dto.Games is { Count: > 0 } games)
            {
                _remoteGames = games;
                BuildGameCombo();
                UpdateAutoBackupState();
            }
        }
        catch (Exception ex)
        {
            // 离线/未登录时不影响本机内置游戏与本地自定义游戏。
            AppLog.Debug($"拉取云存档游戏列表失败：{ex.Message}");
        }
    }

    /// <summary>重建游戏下拉框：内置 3 个在前，自定义在后；尽量保持当前选中项。</summary>
    private void BuildGameCombo(string? selectKey = null)
    {
        _customGames = CustomSaveStore.Load().ToList();
        var target = selectKey ?? _game;

        _rebuildingGames = true;
        try
        {
            GameCombo.Items.Clear();

            foreach (var (key, name) in BuiltinGames)
            {
                GameCombo.Items.Add(new ComboBoxItem { Content = name, Tag = key });
            }

            foreach (var custom in _customGames)
            {
                GameCombo.Items.Add(new ComboBoxItem { Content = custom.Name, Tag = custom.Key });
            }

            // 别人上传过、已对所有人公开的自定义游戏也列出来，直接就能下载还原。
            var localKeys = _customGames.Select(g => g.Key).ToHashSet(StringComparer.Ordinal);
            foreach (var remote in _remoteGames)
            {
                if (remote.Builtin || localKeys.Contains(remote.Key))
                {
                    continue;
                }

                GameCombo.Items.Add(new ComboBoxItem { Content = remote.Name, Tag = remote.Key });
            }

            var index = 0;
            for (var i = 0; i < GameCombo.Items.Count; i++)
            {
                if (GameCombo.Items[i] is ComboBoxItem { Tag: string tag } &&
                    string.Equals(tag, target, StringComparison.Ordinal))
                {
                    index = i;
                    break;
                }
            }

            GameCombo.SelectedIndex = index;
        }
        finally
        {
            _rebuildingGames = false;
        }

        if (GameCombo.SelectedItem is ComboBoxItem { Tag: string selected })
        {
            _game = selected;
        }
    }

    private string GameName(string game)
    {
        if (CustomSaveStore.Find(game) is { } custom)
        {
            return custom.Name;
        }

        // 别人上传过的自定义游戏：本地清单里没有，名字从服务端列表取。
        var remote = _remoteGames.FirstOrDefault(g => string.Equals(g.Key, game, StringComparison.Ordinal));
        if (remote is not null && !string.IsNullOrWhiteSpace(remote.Name))
        {
            return remote.Name;
        }

        foreach (var (key, name) in BuiltinGames)
        {
            if (string.Equals(key, game, StringComparison.Ordinal))
            {
                return name;
            }
        }

        return game;
    }

    /// <summary>
    /// 该游戏的本地存档目录（可自动备份 / 自动还原）。
    /// 自定义游戏用用户填的路径；我的世界这类没有固定目录的返回 null。
    /// </summary>
    private string? FixedSaveDir(string game)
    {
        // 本地清单优先：自己填的路径能改，服务端那份是别人填的。
        if (CustomSaveStore.Find(game) is { } custom)
        {
            return NormalizeSaveDir(custom.SaveDir);
        }

        // 别人共享的游戏：用服务端下发的路径，这样还原到约定位置。
        var remote = _remoteGames.FirstOrDefault(g =>
            !g.Builtin && string.Equals(g.Key, game, StringComparison.Ordinal));
        if (remote is not null)
        {
            return NormalizeSaveDir(remote.SaveDir);
        }

        return game switch
        {
            "pvz" => PvzSaveDir,
            "pvzhybrid" => PvzHybridSaveDir,
            _ => null
        };
    }

    /// <summary>用户目录下这些名字不是「某个人」，替换用户名时不能动。</summary>
    private static readonly HashSet<string> SpecialProfileNames =
        new(StringComparer.OrdinalIgnoreCase) { "Public", "Default", "Default User", "All Users" };

    /// <summary>本机用户目录名（C:\Users\ 下的那一段）。</summary>
    private static string CurrentProfileName()
    {
        var profile = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
        var name = Path.GetFileName(profile.TrimEnd(
            Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar));
        return string.IsNullOrEmpty(name) ? Environment.UserName : name;
    }

    /// <summary>
    /// 存档目录里的用户名要跟着本机走：别人在 Administrator 的电脑上填的
    /// C:\Users\Administrator\...，换到 lenovo 这台机器还原会变成 C:\Users\lenovo\...
    /// 只有路径里确实带 \Users\&lt;用户名&gt;\ 这一段时才替换，其它路径（C:\ProgramData 等）原样返回。
    /// </summary>
    private static string? NormalizeSaveDir(string? raw)
    {
        if (string.IsNullOrWhiteSpace(raw))
        {
            return null;
        }

        // 允许路径里写 %USERPROFILE% / %APPDATA% 这类占位。
        var path = Environment.ExpandEnvironmentVariables(raw.Trim());
        var parts = path.Split(['\\', '/'], StringSplitOptions.None);

        // 结构必须是：盘符 + Users + 用户名 + ...
        if (parts.Length < 3 || parts[0].Length != 2 || parts[0][1] != ':' ||
            !string.Equals(parts[1], "Users", StringComparison.OrdinalIgnoreCase))
        {
            return path;
        }

        var name = parts[2];
        var current = CurrentProfileName();
        if (name.Length == 0 || SpecialProfileNames.Contains(name) ||
            string.Equals(name, current, StringComparison.OrdinalIgnoreCase))
        {
            return path;
        }

        parts[2] = current;
        return string.Join('\\', parts);
    }

    // ---------------- 数据加载 ----------------
    private async Task ReloadAsync()
    {
        try
        {
            var mine = await _service.ListAsync(_game);
            _mySaves.Clear();
            foreach (var item in mine.Saves ?? [])
            {
                _mySaves.Add(item);
            }

            RebuildMinecraftGroups();
            MyEmptyText.Visibility = _mySaves.Count == 0 ? Visibility.Visible : Visibility.Collapsed;

            var shared = await _service.ListSharedAsync(_game);
            _sharedSaves.Clear();
            foreach (var item in shared.Saves ?? [])
            {
                _sharedSaves.Add(item);
            }
            SharedEmptyText.Visibility = _sharedSaves.Count == 0 ? Visibility.Visible : Visibility.Collapsed;

            if (mine.Ok == false && !string.IsNullOrEmpty(mine.Msg))
            {
                ShowInfo(mine.Msg!, InfoBarSeverity.Warning);
            }
        }
        catch (Exception ex)
        {
            ShowInfo($"加载存档失败：{ex.Message}", InfoBarSeverity.Error);
        }
        finally
        {
            UpdateSelectionButtons();
        }
    }

    /// <summary>我的世界按「版本名 + 存档名」折叠；其他游戏保持平铺列表。</summary>
    private void RebuildMinecraftGroups()
    {
        _myGroups.Clear();
        if (!string.Equals(_game, "minecraft", StringComparison.Ordinal))
        {
            MyList.Visibility = Visibility.Visible;
            MyGroupedList.Visibility = Visibility.Collapsed;
            return;
        }

        MyList.Visibility = Visibility.Collapsed;
        MyGroupedList.Visibility = Visibility.Visible;

        var groups = _mySaves
            .GroupBy(i => i.GroupKey)
            .Select(g =>
            {
                var first = g.First();
                return new CloudSaveGroup
                {
                    SaveName = first.SaveName,
                    VersionName = first.VersionName,
                    GameVersion = first.GameVersion,
                    Items = g
                        .OrderByDescending(i => i.SavedAt > 0 ? i.SavedAt : i.CreatedAt)
                        .ThenByDescending(i => i.Id)
                        .ToList()
                };
            })
            .OrderByDescending(g => g.Latest.SavedAt > 0 ? g.Latest.SavedAt : g.Latest.CreatedAt)
            .ThenByDescending(g => g.Latest.Id);

        foreach (var group in groups)
        {
            _myGroups.Add(group);
        }
    }

    private void OnGameChanged(object sender, SelectionChangedEventArgs e)
    {
        if (_rebuildingGames)
        {
            return;
        }

        if (GameCombo.SelectedItem is ComboBoxItem { Tag: string tag })
        {
            _game = tag;
        }
        UpdateAutoBackupState();
        _ = ReloadAsync();
    }

    /// <summary>“自动备份”：我的世界改为安装/配置模组，其他游戏直接压缩固定目录。</summary>
    private void UpdateAutoBackupState()
    {
        if (string.Equals(_game, "minecraft", StringComparison.Ordinal))
        {
            AutoBackupBtn.IsEnabled = true;
            ToolTipService.SetToolTip(AutoBackupBtn, "安装并配置我的世界自动备份模组");
            return;
        }

        if (FixedSaveDir(_game) is not null)
        {
            AutoBackupBtn.IsEnabled = true;
            ToolTipService.SetToolTip(AutoBackupBtn, null);
        }
        else
        {
            AutoBackupBtn.IsEnabled = false;
            ToolTipService.SetToolTip(AutoBackupBtn, "该功能暂不可用 试着拖入存档压缩包上传吧");
        }
    }

    private void OnMySelectionChanged(object sender, SelectionChangedEventArgs e) => UpdateSelectionButtons();

    // ---------------- 自定义游戏 ----------------

    /// <summary>次要文字画刷；取不到就退回灰色，别让一个资源键把弹窗打断。</summary>
    private static Microsoft.UI.Xaml.Media.Brush SecondaryTextBrush()
    {
        if (Application.Current.Resources.TryGetValue("TextFillColorSecondaryBrush", out var value) &&
            value is Microsoft.UI.Xaml.Media.Brush brush)
        {
            return brush;
        }

        return new Microsoft.UI.Xaml.Media.SolidColorBrush(Windows.UI.Color.FromArgb(255, 128, 128, 128));
    }

    /// <summary>
    /// 添加自定义游戏：填名字 + 本机存档目录。名字会登记到服务端（同名直接复用），
    /// 目录只保存在本机，用于「自动备份 / 还原」。
    /// </summary>
    private async void OnAddGameClick(object sender, RoutedEventArgs e)
    {
        var nameBox = new TextBox
        {
            Header = "游戏名",
            PlaceholderText = "例如：泰拉瑞亚"
        };

        var dirBox = new TextBox
        {
            Header = "存档目录",
            PlaceholderText = @"C:\Users\你的名字\Documents\My Games\Terraria"
        };

        var browseBtn = new Button
        {
            Content = "浏览…",
            VerticalAlignment = VerticalAlignment.Bottom
        };
        browseBtn.Click += async (_, _) =>
        {
            try
            {
                var picker = new FolderPicker { SuggestedStartLocation = PickerLocationId.DocumentsLibrary };
                picker.FileTypeFilter.Add("*");
                // 无打包 WinUI：选择器必须显式绑定窗口句柄。
                WinRT.Interop.InitializeWithWindow.Initialize(picker, MainWindow.Hwnd);

                var folder = await picker.PickSingleFolderAsync();
                if (folder is not null)
                {
                    dirBox.Text = folder.Path;
                }
            }
            catch (Exception ex)
            {
                AppLog.Warn($"选择存档目录失败：{ex.Message}");
            }
        };

        var dirRow = new Grid { ColumnSpacing = 8 };
        dirRow.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        dirRow.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        dirRow.Children.Add(dirBox);
        Grid.SetColumn(browseBtn, 1);
        dirRow.Children.Add(browseBtn);

        var tip = new TextBlock
        {
            Text = "存档目录只保存在本机，用于「自动备份」。游戏名会同步到云端，其他人也能看到这款游戏的共享存档。",
            FontSize = 12,
            TextWrapping = TextWrapping.Wrap,
            Foreground = SecondaryTextBrush()
        };

        var panel = new StackPanel { Spacing = 12, MinWidth = 400 };
        panel.Children.Add(nameBox);
        panel.Children.Add(dirRow);
        panel.Children.Add(tip);

        var listHost = new StackPanel { Spacing = 6 };
        var listTitle = new TextBlock
        {
            Text = "已添加的自定义游戏",
            Margin = new Thickness(0, 6, 0, 0),
            FontSize = 12,
            Foreground = SecondaryTextBrush()
        };

        // 删除按钮直接改本地清单，列表与下拉框同步重建。
        void RenderCustomList()
        {
            listHost.Children.Clear();

            var customs = CustomSaveStore.Load().ToList();
            listTitle.Visibility = customs.Count == 0 ? Visibility.Collapsed : Visibility.Visible;

            foreach (var custom in customs)
            {
                var row = new Grid { ColumnSpacing = 8 };
                row.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                row.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });

                var text = new TextBlock
                {
                    Text = $"{custom.Name} · {custom.SaveDir}",
                    TextTrimming = TextTrimming.CharacterEllipsis,
                    VerticalAlignment = VerticalAlignment.Center,
                    FontSize = 12
                };
                row.Children.Add(text);

                var removeBtn = new Button { Content = "删除", FontSize = 12 };
                removeBtn.Click += (_, _) =>
                {
                    CustomSaveStore.Remove(custom.Key);
                    RenderCustomList();

                    // BuildGameCombo 屏蔽了 SelectionChanged，这里要自己补一次加载。
                    BuildGameCombo();
                    UpdateAutoBackupState();
                    _ = ReloadAsync();
                };
                Grid.SetColumn(removeBtn, 1);
                row.Children.Add(removeBtn);

                listHost.Children.Add(row);
            }
        }

        panel.Children.Add(listTitle);
        panel.Children.Add(listHost);
        RenderCustomList();

        var dialog = new ContentDialog
        {
            XamlRoot = XamlRoot,
            Title = "添加自定义游戏",
            Content = panel,
            PrimaryButtonText = "确定",
            CloseButtonText = "取消",
            DefaultButton = ContentDialogButton.Primary
        };

        if (await dialog.ShowAsync() != ContentDialogResult.Primary)
        {
            return;
        }

        var name = nameBox.Text.Trim();
        var dir = dirBox.Text.Trim().Trim('"');

        if (name.Length == 0 || dir.Length == 0)
        {
            ShowInfo("请填写游戏名和存档目录", InfoBarSeverity.Warning);
            return;
        }

        // 目录不存在不阻断：用户可能还没装游戏，路径先存着，备份时会提示。
        if (!Directory.Exists(dir))
        {
            ShowInfo($"目录不存在，已按原样保存：{dir}", InfoBarSeverity.Warning);
        }

        AddGameBtn.IsEnabled = false;
        try
        {
            var existing = CustomSaveStore.FindByName(name);
            var key = existing?.Key ?? string.Empty;
            var localOnly = existing?.LocalOnly ?? false;

            if (string.IsNullOrWhiteSpace(key) || localOnly)
            {
                // 先问服务端要 key：同名会复用同一条，避免同一款游戏被拆成多个 key。
                try
                {
                    var reg = await _service.RegisterGameAsync(name, dir);
                    if (reg.Ok && !string.IsNullOrWhiteSpace(reg.Key))
                    {
                        key = reg.Key;
                        localOnly = false;
                    }
                    else
                    {
                        key = $"local_{Guid.NewGuid():N}"[..14];
                        localOnly = true;
                    }
                }
                catch (Exception ex)
                {
                    AppLog.Warn($"注册自定义游戏失败：{ex.Message}");
                    key = $"local_{Guid.NewGuid():N}"[..14];
                    localOnly = true;
                }
            }

            CustomSaveStore.Upsert(new CustomSaveGame
            {
                Key = key,
                Name = name,
                SaveDir = dir,
                LocalOnly = localOnly
            });

            BuildGameCombo(key);
            UpdateAutoBackupState();
            await ReloadAsync();

            ShowInfo(
                localOnly
                    ? $"已添加「{name}」（仅本机可用，云端暂未同步）"
                    : $"已添加「{name}」",
                localOnly ? InfoBarSeverity.Warning : InfoBarSeverity.Success);
        }
        catch (Exception ex)
        {
            AppLog.Error("添加自定义云存档游戏失败。", ex);
            ShowInfo($"添加失败：{ex.Message}", InfoBarSeverity.Error);
        }
        finally
        {
            AddGameBtn.IsEnabled = true;
        }
    }

    private void UpdateSelectionButtons()
    {
        var count = MyList.SelectedItems.Count;
        DownloadBtn.IsEnabled = count > 0;
        ShareBtn.IsEnabled = count > 0;
    }

    // ---------------- 我的世界模组安装 ----------------

    private sealed class McInstance
    {
        public string Name { get; init; } = string.Empty;
        public string McVersion { get; init; } = string.Empty;
        public string Loader { get; init; } = "vanilla";
        public string GameDir { get; init; } = string.Empty;
    }

    private async Task ConfigureMinecraftModAsync()
    {
        if (SessionState.Offline || string.IsNullOrWhiteSpace(SessionState.Username))
        {
            ShowInfo("请先登录在线账号，模组上传需要账号信息", InfoBarSeverity.Warning);
            return;
        }

        // 不再只认 %APPDATA%\.minecraft：分层扫描环境变量、启动器配置和固定磁盘浅扫。
        // 扫描可能耗时，放到后台线程，避免打开弹窗时卡 UI。
        var instances = await Task.Run(ScanAllMcInstances);

        ContentDialog? dialog = null;
        var combo = new ComboBox { MinWidth = 460 };
        void FillCombo()
        {
            combo.Items.Clear();
            foreach (var instance in instances)
            {
                var version = string.IsNullOrWhiteSpace(instance.McVersion) ? "版本未知" : "MC " + instance.McVersion;
                combo.Items.Add(new ComboBoxItem
                {
                    Content = $"{instance.Name} · {version} · {LoaderName(instance.Loader)}",
                    Tag = instance
                });
            }
            if (combo.Items.Count > 0)
            {
                combo.SelectedIndex = 0;
            }
            if (dialog is not null)
            {
                dialog.IsPrimaryButtonEnabled = combo.Items.Count > 0;
            }
        }
        FillCombo();

        var manualBtn = new Button { Content = "手动选择整合包目录…" };
        manualBtn.Click += async (_, _) =>
        {
            var picked = await PickFolderAsync();
            if (string.IsNullOrWhiteSpace(picked))
            {
                return;
            }
            var found = await Task.Run(() => ScanMcInstances(picked));
            if (found.Count == 0)
            {
                ShowInfo("这个目录里没有识别到我的世界实例（需要包含 versions、mods 或 saves）",
                    InfoBarSeverity.Warning);
                return;
            }
            foreach (var instance in found)
            {
                if (!instances.Any(i => string.Equals(i.GameDir, instance.GameDir, StringComparison.OrdinalIgnoreCase)))
                {
                    instances.Add(instance);
                }
            }
            FillCombo();
            combo.SelectedItem = combo.Items
                .OfType<ComboBoxItem>()
                .LastOrDefault(item => item.Tag is McInstance mi
                    && found.Any(f => string.Equals(f.GameDir, mi.GameDir, StringComparison.OrdinalIgnoreCase)));
        };

        var rescanBtn = new Button { Content = "重新扫描" };
        rescanBtn.Click += async (_, _) =>
        {
            rescanBtn.IsEnabled = false;
            try
            {
                MinecraftLocator.InvalidateSearchCache();
                var list = await Task.Run(ScanAllMcInstances);
                instances.Clear();
                instances.AddRange(list);
                FillCombo();
            }
            finally
            {
                rescanBtn.IsEnabled = true;
            }
        };

        var pathRow = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 10 };
        pathRow.Children.Add(manualBtn);
        pathRow.Children.Add(rescanBtn);

        var time1 = new TextBox { Header = "早上窗口备份时间", Text = "09:35", Width = 150 };
        var time2 = new TextBox { Header = "上午窗口备份时间", Text = "11:43", Width = 150 };
        var time3 = new TextBox { Header = "下午窗口备份时间", Text = "16:03", Width = 150 };
        var timesRow = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 10 };
        timesRow.Children.Add(time1);
        timesRow.Children.Add(time2);
        timesRow.Children.Add(time3);

        void LoadExistingTimes()
        {
            if (combo.SelectedItem is ComboBoxItem { Tag: McInstance selected })
            {
                LoadMinecraftSchedule(selected, time1, time2, time3);
            }
        }

        combo.SelectionChanged += (_, _) => LoadExistingTimes();
        LoadExistingTimes();

        var info = new TextBlock
        {
            Text = instances.Count > 0
                ? "安装前请先退出我的世界。默认在 09:35 / 11:43 / 16:03 自动备份并上传，"
                  + "时间可以在这里改；首次安装后可用 /autobackup now 立即测试。"
                : "没有自动扫描到我的世界目录。请点「手动选择整合包目录…」，选择包含 versions / mods / saves 的目录。",
            TextWrapping = TextWrapping.Wrap,
            FontSize = 12,
            Foreground = SecondaryTextBrush()
        };

        var panel = new StackPanel { Spacing = 12, MinWidth = 480 };
        panel.Children.Add(combo);
        panel.Children.Add(pathRow);
        panel.Children.Add(timesRow);
        panel.Children.Add(info);

        dialog = new ContentDialog
        {
            XamlRoot = XamlRoot,
            Title = "我的世界自动备份模组",
            Content = panel,
            PrimaryButtonText = "安装并配置",
            CloseButtonText = "取消",
            DefaultButton = ContentDialogButton.Primary,
            IsPrimaryButtonEnabled = combo.Items.Count > 0
        };
        if (await dialog.ShowAsync() != ContentDialogResult.Primary)
        {
            return;
        }
        if (combo.SelectedItem is not ComboBoxItem { Tag: McInstance target })
        {
            return;
        }

        try
        {
            var unknownJar = string.IsNullOrWhiteSpace(target.McVersion) || target.Loader == "unknown";
            var jarName = unknownJar ? "autobackup.jar" : $"autobackup-{target.Loader}-{target.McVersion}.jar";
            var jarPath = Path.Combine(AppContext.BaseDirectory, "minecraft-mods", jarName);
            // 安装包不再内置模组 jar，缺失时仍写好配置，提示用户手动放入。
            var bundled = File.Exists(jarPath);

            var modsDir = Path.Combine(target.GameDir, "mods");
            Directory.CreateDirectory(modsDir);
            var installedJar = Path.Combine(modsDir, jarName);
            if (bundled)
            {
                File.Copy(jarPath, installedJar, overwrite: true);
            }

            var configDir = Path.Combine(target.GameDir, "config");
            Directory.CreateDirectory(configDir);
            var configPath = Path.Combine(configDir, "autobackup.json");
            WriteMinecraftBackupConfig(configPath, time1.Text, time2.Text, time3.Text);
            // 记住这台机器上选中的实例，下次直接命中（换电脑不会沿用旧绝对路径）。
            MinecraftLocator.Remember(target.Name, target.McVersion, target.GameDir);

            var fabricApiMissing = string.Equals(target.Loader, "fabric", StringComparison.Ordinal)
                && !Directory.GetFiles(modsDir, "fabric-api*.jar").Any();

            var result = new StackPanel { Spacing = 8 };
            if (bundled)
            {
                result.Children.Add(new TextBlock
                {
                    Text = $"已安装到：{installedJar}",
                    TextWrapping = TextWrapping.Wrap,
                    IsTextSelectionEnabled = true
                });
            }
            else
            {
                result.Children.Add(new TextBlock
                {
                    Text = unknownJar
                        ? "已写入自动上传配置；请确认 mods 里已有你手动放入的备份模组 jar。"
                        : $"安装包未内置 {jarName}，请手动下载后放到下面的目录：",
                    TextWrapping = TextWrapping.Wrap
                });
                result.Children.Add(new TextBlock
                {
                    Text = modsDir,
                    TextWrapping = TextWrapping.Wrap,
                    IsTextSelectionEnabled = true,
                    FontSize = 12,
                    Foreground = SecondaryTextBrush()
                });
            }
            result.Children.Add(new TextBlock
            {
                Text = $"配置：{configPath}",
                TextWrapping = TextWrapping.Wrap,
                IsTextSelectionEnabled = true
            });
            result.Children.Add(new TextBlock
            {
                Text = "进入游戏后输入 /autobackup now 可立即备份一次。",
                TextWrapping = TextWrapping.Wrap,
                FontSize = 12,
                Foreground = SecondaryTextBrush()
            });
            if (fabricApiMissing)
            {
                result.Children.Add(new TextBlock
                {
                    Text = "注意：mods 里没有 Fabric API，请先安装对应版本的 Fabric API。",
                    TextWrapping = TextWrapping.Wrap,
                    Foreground = new Microsoft.UI.Xaml.Media.SolidColorBrush(Microsoft.UI.Colors.OrangeRed)
                });
            }

            var done = new ContentDialog
            {
                XamlRoot = XamlRoot,
                Title = "安装完成",
                Content = result,
                CloseButtonText = "知道了"
            };
            await done.ShowAsync();
        }
        catch (Exception ex)
        {
            AppLog.Error("安装我的世界备份模组失败。", ex);
            ShowInfo($"安装失败：{ex.Message}", InfoBarSeverity.Error);
        }
    }

    /// <summary>扫描 versions/*，识别加载器与游戏版本（复用 MinecraftLocator）。</summary>
    private static List<McInstance> ScanMcInstances(string mcDir)
    {
        return MinecraftLocator.ScanInstances(mcDir)
            .Select(i => new McInstance
            {
                Name = i.Name,
                McVersion = i.McVersion,
                Loader = i.Loader,
                GameDir = i.GameDir
            })
            .ToList();
    }

    /// <summary>扫描全部已发现目录，按游戏目录去重。</summary>
    private static List<McInstance> ScanAllMcInstances()
    {
        return MinecraftLocator.SearchRoots()
            .Distinct(StringComparer.OrdinalIgnoreCase)
            .SelectMany(ScanMcInstances)
            .GroupBy(i => i.GameDir, StringComparer.OrdinalIgnoreCase)
            .Select(g => g.First())
            .OrderBy(i => i.Name, StringComparer.OrdinalIgnoreCase)
            .ToList();
    }

    private static string LoaderName(string loader) => loader switch
    {
        "fabric" => "Fabric",
        "forge" => "Forge",
        "neoforge" => "NeoForge",
        "unknown" => "整合包",
        _ => "原版"
    };

    /// <summary>已有配置时把自定义时间读回输入框，避免重复安装被重置。</summary>
    private static void LoadMinecraftSchedule(
        McInstance instance, TextBox morning, TextBox noon, TextBox afternoon)
    {
        var configPath = Path.Combine(instance.GameDir, "config", "autobackup.json");
        if (!File.Exists(configPath))
        {
            return;
        }

        try
        {
            if (JsonNode.Parse(File.ReadAllText(configPath)) is not JsonObject root)
            {
                return;
            }
            if (root["schedule"] is not JsonObject schedule
                || schedule["slots"] is not JsonArray slots)
            {
                return;
            }
            var boxes = new[] { morning, noon, afternoon };
            for (var i = 0; i < boxes.Length && i < slots.Count; i++)
            {
                if (slots[i] is JsonObject slot && slot["at"] is JsonValue value
                    && value.TryGetValue<string>(out var text) && !string.IsNullOrWhiteSpace(text))
                {
                    boxes[i].Text = text;
                }
            }
        }
        catch
        {
            // 配置损坏就用默认时间
        }
    }

    /// <summary>写入模组的定时备份、上传与保留规则。</summary>
    private static void WriteMinecraftBackupConfig(
        string path, string morning, string noon, string afternoon)
    {
        static string TimeOr(string value, string fallback)
        {
            return TimeSpan.TryParseExact(value.Trim(), @"h\:mm", null, out _)
                ? value.Trim()
                : fallback;
        }
        JsonObject root;
        try
        {
            root = File.Exists(path)
                ? JsonNode.Parse(File.ReadAllText(path)) as JsonObject ?? new JsonObject()
                : new JsonObject();
        }
        catch
        {
            root = new JsonObject();
        }

        root["enabled"] = true;
        root["intervalMinutes"] = 0;
        root["keepBackups"] = 5;
        root["backupOnStart"] = false;
        root["backupOnStop"] = false;
        root["compressLevel"] = 6;

        static JsonObject Slot(string start, string end, string at) => new()
        {
            ["start"] = start, ["end"] = end, ["at"] = at
        };
        root["schedule"] = new JsonObject
        {
            ["enabled"] = true,
            ["slots"] = new JsonArray(
                Slot("08:00", "10:00", TimeOr(morning, "09:35")),
                Slot("10:00", "12:00", TimeOr(noon, "11:43")),
                Slot("14:00", "17:00", TimeOr(afternoon, "16:03")))
        };
        root["retention"] = new JsonObject
        {
            ["latest"] = 3,
            ["days"] = new JsonArray(JsonValue.Create(1), JsonValue.Create(3))
        };

        var upload = root["upload"] as JsonObject ?? new JsonObject();
        upload["enabled"] = true;
        upload["url"] = SessionState.OnlineBaseUrl + "/api/save/mod/upload";
        upload["token"] = "wdsjycd";
        upload["username"] = SessionState.Username;
        upload["game"] = "minecraft";
        upload["fieldName"] = "file";
        upload["timeoutSeconds"] = 600;
        root["upload"] = upload;

        Directory.CreateDirectory(Path.GetDirectoryName(path)!);
        File.WriteAllText(path, root.ToJsonString(new JsonSerializerOptions { WriteIndented = true }));
    }

    // ---------------- 自动备份 ----------------
    private async void OnAutoBackup(object sender, RoutedEventArgs e)
    {
        if (string.Equals(_game, "minecraft", StringComparison.Ordinal))
        {
            await ConfigureMinecraftModAsync();
            return;
        }

        var saveDir = FixedSaveDir(_game);
        if (saveDir is null)
        {
            ShowInfo("该功能暂不可用 试着拖入存档压缩包上传吧", InfoBarSeverity.Warning);
            return;
        }
        if (!Directory.Exists(saveDir))
        {
            ShowInfo($"未找到存档目录：{saveDir}", InfoBarSeverity.Warning);
            return;
        }

        var tempZip = Path.Combine(Path.GetTempPath(), $"eya_pvz_{Guid.NewGuid():N}.zip");
        try
        {
            ShowTransferStage("正在打包存档…");
            await Task.Run(() =>
                ZipFile.CreateFromDirectory(saveDir, tempZip, CompressionLevel.Optimal, includeBaseDirectory: false));
            var result = await _service.UploadAsync(
                _game, tempZip, null, null, "auto", FixedSaveDir(_game),
                new Progress<CloudTransferProgress>(OnTransferProgress));
            if (result.Ok)
            {
                ShowInfo("自动备份成功", InfoBarSeverity.Success);
                await ReloadAsync();
            }
            else
            {
                ShowInfo(result.Msg ?? "上传失败", InfoBarSeverity.Error);
            }
        }
        catch (Exception ex)
        {
            ShowInfo($"自动备份失败：{ex.Message}", InfoBarSeverity.Error);
        }
        finally
        {
            TryDelete(tempZip);
            HideTransfer();
        }
    }

    // ---------------- 下载 / 还原 ----------------
    private async void OnDownloadSelected(object sender, RoutedEventArgs e)
    {
        var targets = MyList.SelectedItems.Cast<CloudSaveItem>().ToList();
        foreach (var item in targets)
        {
            await RestoreAsync(item);
        }
    }

    private async void OnMenuDownloadTo(object sender, RoutedEventArgs e)
    {
        if (GetMenuItem(sender) is { } item)
        {
            await DownloadToFolderAsync(item);
        }
    }

    private async void OnMenuRestore(object sender, RoutedEventArgs e)
    {
        if (GetMenuItem(sender) is { } item)
        {
            await RestoreAsync(item);
        }
    }

    private async void OnMenuShare(object sender, RoutedEventArgs e)
    {
        if (GetMenuItem(sender) is { } item)
        {
            await ShareAsync([item.Id]);
        }
    }

    private async void OnMenuUnshare(object sender, RoutedEventArgs e)
    {
        if (GetMenuItem(sender) is { } item)
        {
            await ShareAsync([item.Id], shared: false);
        }
    }

    private async void OnMenuDelete(object sender, RoutedEventArgs e)
    {
        if (GetMenuItem(sender) is not { } item)
        {
            return;
        }

        var dialog = new ContentDialog
        {
            XamlRoot = XamlRoot,
            Title = "删除存档",
            Content = new TextBlock
            {
                Text = $"确定删除存档「{item.Name}」？\n服务器上的存档文件也会一并删除，无法恢复。",
                TextWrapping = TextWrapping.Wrap
            },
            PrimaryButtonText = "删除",
            CloseButtonText = "取消",
            DefaultButton = ContentDialogButton.Close
        };
        if (await dialog.ShowAsync() != ContentDialogResult.Primary)
        {
            return;
        }

        try
        {
            var result = await _service.DeleteAsync([item.Id]);
            if (result.Ok)
            {
                ShowInfo($"已删除存档「{item.Name}」", InfoBarSeverity.Success);
                await ReloadAsync();
            }
            else
            {
                ShowInfo(result.Msg ?? "删除失败", InfoBarSeverity.Error);
            }
        }
        catch (Exception ex)
        {
            ShowInfo($"删除失败：{ex.Message}", InfoBarSeverity.Error);
        }
    }

    private async void OnMenuSharedDownloadTo(object sender, RoutedEventArgs e)
    {
        if (GetMenuItem(sender) is { } item)
        {
            await DownloadToFolderAsync(item);
        }
    }

    private async void OnMenuSharedRestore(object sender, RoutedEventArgs e)
    {
        if (GetMenuItem(sender) is { } item)
        {
            await RestoreAsync(item);
        }
    }

    /// <summary>
    /// 右键菜单用代码构建：避免在 DataTemplate 内对 ContextFlyout 做 x:Bind 触发 XAML 编译问题。
    /// </summary>
    private void OnMyItemRightTapped(object sender, RightTappedRoutedEventArgs e)
    {
        if (sender is not FrameworkElement element || element.DataContext is not CloudSaveItem item)
        {
            return;
        }
        BuildItemMenu(item).ShowAt(element, new FlyoutShowOptions { Position = e.GetPosition(element) });
        e.Handled = true;
    }

    /// <summary>折叠组里的历史存档：右键只操作选中的这一份。</summary>
    private void OnMyGroupItemRightTapped(object sender, RightTappedRoutedEventArgs e)
    {
        if (sender is not FrameworkElement element || element.DataContext is not CloudSaveItem item)
        {
            return;
        }
        BuildItemMenu(item).ShowAt(element, new FlyoutShowOptions { Position = e.GetPosition(element) });
        e.Handled = true;
    }

    /// <summary>折叠组标题：默认操作最新一份存档。</summary>
    private void OnMyGroupRightTapped(object sender, RightTappedRoutedEventArgs e)
    {
        if (sender is not FrameworkElement element || element.DataContext is not CloudSaveGroup group)
        {
            return;
        }

        var flyout = new MenuFlyout();
        flyout.Items.Add(BuildGroupMenuItem("还原最新存档", group, OnGroupRestoreLatest));
        flyout.Items.Add(BuildGroupMenuItem("下载最新存档", group, OnGroupDownloadLatest));
        flyout.Items.Add(new MenuFlyoutSeparator());
        flyout.Items.Add(BuildGroupMenuItem("共享最新存档", group, OnGroupShareLatest));
        flyout.ShowAt(element, new FlyoutShowOptions { Position = e.GetPosition(element) });
        e.Handled = true;
    }

    private MenuFlyout BuildItemMenu(CloudSaveItem item)
    {
        var flyout = new MenuFlyout();
        flyout.Items.Add(BuildMenuItem("备  注", item, OnMenuRemark));
        flyout.Items.Add(BuildMenuItem("下载到指定文件夹", item, OnMenuDownloadTo));
        flyout.Items.Add(new MenuFlyoutSeparator());
        flyout.Items.Add(BuildMenuItem("还原此存档", item, OnMenuRestore));
        // 已共享的存档，菜单项改为「取消共享」。
        flyout.Items.Add(item.Shared
            ? BuildMenuItem("取消共享", item, OnMenuUnshare)
            : BuildMenuItem("共享存档", item, OnMenuShare));
        flyout.Items.Add(new MenuFlyoutSeparator());
        flyout.Items.Add(BuildMenuItem("删除此存档", item, OnMenuDelete));
        return flyout;
    }

    private static MenuFlyoutItem BuildGroupMenuItem(string text, CloudSaveGroup group, RoutedEventHandler handler)
    {
        var menuItem = new MenuFlyoutItem { Text = text, Tag = group };
        menuItem.Click += handler;
        return menuItem;
    }

    private async void OnGroupRestoreLatest(object sender, RoutedEventArgs e)
    {
        if (GetGroupMenuItem(sender) is { } group)
        {
            await RestoreAsync(group.Latest);
        }
    }

    private async void OnGroupDownloadLatest(object sender, RoutedEventArgs e)
    {
        if (GetGroupMenuItem(sender) is { } group)
        {
            await DownloadToFolderAsync(group.Latest);
        }
    }

    private async void OnGroupShareLatest(object sender, RoutedEventArgs e)
    {
        if (GetGroupMenuItem(sender) is { } group)
        {
            await ShareAsync([group.Latest.Id]);
        }
    }

    private static CloudSaveGroup? GetGroupMenuItem(object sender)
    {
        return sender is FrameworkElement { Tag: CloudSaveGroup group } ? group : null;
    }

    private void OnSharedItemRightTapped(object sender, RightTappedRoutedEventArgs e)
    {
        if (sender is not FrameworkElement element || element.DataContext is not CloudSaveItem item)
        {
            return;
        }
        var flyout = new MenuFlyout();
        flyout.Items.Add(BuildMenuItem("下载到指定文件夹", item, OnMenuSharedDownloadTo));
        flyout.Items.Add(BuildMenuItem("还原此存档", item, OnMenuSharedRestore));
        flyout.ShowAt(element, new FlyoutShowOptions { Position = e.GetPosition(element) });
        e.Handled = true;
    }

    private static MenuFlyoutItem BuildMenuItem(string text, CloudSaveItem item, RoutedEventHandler handler)
    {
        var menuItem = new MenuFlyoutItem { Text = text, Tag = item };
        menuItem.Click += handler;
        return menuItem;
    }

    /// <summary>从菜单项取回其绑定的存档条目（优先 Tag，其次 DataContext）。</summary>
    private static CloudSaveItem? GetMenuItem(object sender)
    {
        if (sender is FrameworkElement element)
        {
            if (element.Tag is CloudSaveItem tagged)
            {
                return tagged;
            }
            if (element.DataContext is CloudSaveItem contexted)
            {
                return contexted;
            }
        }
        return null;
    }

    /// <summary>
    /// 下载并解压到目标目录（植物大战僵尸为固定目录；我的世界需选择目录）。
    /// 还原是「替换」而非「合并」：直接解压会把新旧存档混在一起（旧存档残留的文件不会被清掉），
    /// 所以先弹窗确认，确认后清空目标目录再解压。
    /// </summary>
    private async Task RestoreAsync(CloudSaveItem item)
    {
        if (string.Equals(item.Game, "minecraft", StringComparison.Ordinal))
        {
            await RestoreMinecraftAsync(item);
            return;
        }

        var destDir = await ResolveRestoreDirAsync(item);
        if (destDir is null)
        {
            return;
        }

        // 路径可能来自服务端（别人填的），清空前必须确认不是盘根/系统目录。
        if (!IsSafeToClear(destDir))
        {
            ShowInfo($"拒绝还原到该目录（路径过于宽泛）：{destDir}", InfoBarSeverity.Error);
            return;
        }

        if (!await ConfirmRestoreAsync(destDir))
        {
            return;
        }

        var tempDir = Path.Combine(Path.GetTempPath(), $"eya_save_{Guid.NewGuid():N}");
        Directory.CreateDirectory(tempDir);
        try
        {
            var (ok, zipPath, msg) = await _service.DownloadFastAsync(
                item.Id, tempDir, new Progress<CloudTransferProgress>(OnTransferProgress));
            if (!ok || string.IsNullOrWhiteSpace(zipPath))
            {
                ShowInfo(msg ?? "下载失败", InfoBarSeverity.Error);
                return;
            }
            ShowTransferStage("正在解压存档…");
            Directory.CreateDirectory(destDir);
            ClearDirectoryContents(destDir);
            ZipFile.ExtractToDirectory(zipPath, destDir, overwriteFiles: true);
            ShowInfo($"已还原到：{destDir}", InfoBarSeverity.Success);
        }
        catch (Exception ex)
        {
            ShowInfo($"还原失败：{ex.Message}", InfoBarSeverity.Error);
        }
        finally
        {
            TryDeleteDirectory(tempDir);
            HideTransfer();
        }
    }

    // ---------------- 我的世界还原 ----------------

    /// <summary>
    /// 我的世界按上传时记录的 savePath 精确还原到 saves 目录。
    /// 目标文件夹已存在时自动加时间后缀，绝不覆盖原存档。
    /// </summary>
    private async Task RestoreMinecraftAsync(CloudSaveItem item)
    {
        var (savesDir, folderName, canceled) = await ResolveMinecraftSavesDirAsync(item);
        if (canceled)
        {
            ShowInfo("已取消还原", InfoBarSeverity.Informational);
            return;
        }
        if (string.IsNullOrWhiteSpace(savesDir))
        {
            var picked = await PickFolderAsync();
            if (string.IsNullOrWhiteSpace(picked))
            {
                ShowInfo("已取消还原", InfoBarSeverity.Informational);
                return;
            }
            savesDir = ResolveSavesFromPicked(picked);
        }

        if (!IsSafeToClear(savesDir))
        {
            ShowInfo($"拒绝还原到该目录（路径过于宽泛）：{savesDir}", InfoBarSeverity.Error);
            return;
        }

        if (!await ConfirmMinecraftRestoreAsync(item, savesDir))
        {
            return;
        }

        var tempDir = Path.Combine(Path.GetTempPath(), $"eya_mc_{Guid.NewGuid():N}");
        Directory.CreateDirectory(tempDir);
        try
        {
            var (ok, zipPath, msg) = await _service.DownloadFastAsync(
                item.Id, tempDir, new Progress<CloudTransferProgress>(OnTransferProgress));
            if (!ok || string.IsNullOrWhiteSpace(zipPath))
            {
                ShowInfo(msg ?? "下载失败", InfoBarSeverity.Error);
                return;
            }

            ShowTransferStage("正在解压存档…");
            var extractDir = Path.Combine(tempDir, "extract");
            Directory.CreateDirectory(extractDir);
            ZipFile.ExtractToDirectory(zipPath, extractDir);

            // 模组 zip 顶层是存档文件夹；老格式没有顶层目录时，把内容塞进一个文件夹。
            var entries = Directory.GetFileSystemEntries(extractDir);
            var sourceRoot = entries.Length == 1 && Directory.Exists(entries[0])
                ? entries[0]
                : extractDir;

            var originalName = SafeFolderName(
                !string.IsNullOrWhiteSpace(folderName) ? folderName :
                !string.IsNullOrWhiteSpace(item.SaveFolder) ? item.SaveFolder :
                !string.IsNullOrWhiteSpace(item.SaveName) ? item.SaveName : "存档");

            var targetName = originalName;
            var targetPath = Path.Combine(savesDir, targetName);
            if (Directory.Exists(targetPath))
            {
                targetName = $"{originalName} (还原于 {DateTime.Now:yyyy-MM-dd HH-mm-ss})";
                targetPath = Path.Combine(savesDir, targetName);
            }

            Directory.CreateDirectory(savesDir);
            if (string.Equals(sourceRoot, extractDir, StringComparison.OrdinalIgnoreCase))
            {
                Directory.CreateDirectory(targetPath);
                CopyDirectoryContents(extractDir, targetPath);
            }
            else
            {
                MoveDirectory(sourceRoot, targetPath);
            }

            await ShowRestoreSuccessAsync(item, targetPath, targetName != originalName);
        }
        catch (Exception ex)
        {
            ShowInfo($"还原失败：{ex.Message}", InfoBarSeverity.Error);
        }
        finally
        {
            TryDeleteDirectory(tempDir);
            HideTransfer();
        }
    }

    /// <summary>
    /// 解析还原目标：优先用备份时的原路径（同机可用），否则按整合包名 + 游戏版本在本机搜索实例。
    /// </summary>
    private async Task<(string? savesDir, string? folderName, bool canceled)> ResolveMinecraftSavesDirAsync(
        CloudSaveItem item)
    {
        var folderName = !string.IsNullOrWhiteSpace(item.SaveFolder) ? item.SaveFolder : item.SaveName;

        var full = NormalizeSaveDir(item.SavePath);
        if (!string.IsNullOrWhiteSpace(full))
        {
            var trimmed = full.TrimEnd('\\', '/');
            var parent = Path.GetDirectoryName(trimmed);
            var name = Path.GetFileName(trimmed);
            if (!string.IsNullOrWhiteSpace(parent) && Directory.Exists(parent))
            {
                return (parent, name, false);
            }
        }

        var candidates = MinecraftLocator.FindCandidates(item.VersionName, item.GameVersion);
        if (candidates.Count == 1)
        {
            MinecraftLocator.Remember(item.VersionName, item.GameVersion, candidates[0].InstanceDir);
            return (candidates[0].SavesDir, folderName, false);
        }
        if (candidates.Count == 0)
        {
            return (null, folderName, false);
        }

        var combo = new ComboBox { MinWidth = 520 };
        foreach (var candidate in candidates)
        {
            combo.Items.Add(new ComboBoxItem
            {
                Content = $"{candidate.Name} · MC {candidate.McVersion} · " +
                          $"{LoaderName(candidate.Loader)} · {candidate.GameDir}",
                Tag = candidate
            });
        }
        combo.SelectedIndex = 0;

        var body = new StackPanel { Spacing = 8 };
        body.Children.Add(new TextBlock
        {
            Text = "没有找到备份时的原路径，已按整合包名和游戏版本在本机搜索到多个实例：",
            TextWrapping = TextWrapping.Wrap
        });
        body.Children.Add(combo);
        body.Children.Add(new TextBlock
        {
            Text = "请选择要还原到的整合包，选错会还原到别的实例的 saves 目录。",
            TextWrapping = TextWrapping.Wrap,
            FontSize = 12,
            Foreground = SecondaryTextBrush()
        });

        var dialog = new ContentDialog
        {
            XamlRoot = XamlRoot,
            Title = $"还原存档 · {item.SaveName}",
            Content = body,
            PrimaryButtonText = "使用此实例",
            SecondaryButtonText = "手动选择…",
            CloseButtonText = "取消",
            DefaultButton = ContentDialogButton.Primary
        };

        var result = await dialog.ShowAsync();
        if (result == ContentDialogResult.Secondary)
        {
            var picked = await PickFolderAsync();
            if (string.IsNullOrWhiteSpace(picked))
            {
                return (null, folderName, true);
            }

            var savesDir = ResolveSavesFromPicked(picked);
            var instanceDir = Path.GetDirectoryName(savesDir.TrimEnd('\\', '/'));
            if (!string.IsNullOrWhiteSpace(instanceDir) && Directory.Exists(instanceDir))
            {
                MinecraftLocator.Remember(item.VersionName, item.GameVersion, instanceDir);
            }
            return (savesDir, folderName, false);
        }
        if (result != ContentDialogResult.Primary
            || combo.SelectedItem is not ComboBoxItem { Tag: McInstanceInfo selected })
        {
            return (null, folderName, true);
        }

        MinecraftLocator.Remember(item.VersionName, item.GameVersion, selected.InstanceDir);
        return (selected.SavesDir, folderName, false);
    }

    /// <summary>用户手动选的目录可能是实例目录、.minecraft 目录或 saves 目录，统一解析到 saves。</summary>
    private static string ResolveSavesFromPicked(string picked)
    {
        var trimmed = picked.TrimEnd('\\', '/');
        if (string.Equals(Path.GetFileName(trimmed), "saves", StringComparison.OrdinalIgnoreCase))
        {
            return trimmed;
        }
        var saves = Path.Combine(trimmed, "saves");
        return Directory.Exists(saves) ? saves : trimmed;
    }

    private async Task<bool> ConfirmMinecraftRestoreAsync(CloudSaveItem item, string savesDir)
    {
        var body = new StackPanel { Spacing = 8 };
        body.Children.Add(new TextBlock
        {
            Text = $"存档：{item.SaveName}（{item.VersionName}）",
            TextWrapping = TextWrapping.Wrap
        });
        body.Children.Add(new TextBlock
        {
            Text = $"还原到：{savesDir}",
            IsTextSelectionEnabled = true,
            FontFamily = new Microsoft.UI.Xaml.Media.FontFamily("Consolas"),
            TextWrapping = TextWrapping.Wrap
        });
        body.Children.Add(new TextBlock
        {
            Text = "不会覆盖现有存档；如果同名文件夹已存在，会自动加时间后缀。请先退出我的世界再还原。",
            TextWrapping = TextWrapping.Wrap,
            FontSize = 12,
            Foreground = SecondaryTextBrush()
        });

        var dialog = new ContentDialog
        {
            XamlRoot = XamlRoot,
            Title = "还原我的世界存档",
            Content = body,
            PrimaryButtonText = "还原",
            CloseButtonText = "取消",
            DefaultButton = ContentDialogButton.Close
        };
        return await dialog.ShowAsync() == ContentDialogResult.Primary;
    }

    private async Task ShowRestoreSuccessAsync(CloudSaveItem item, string targetPath, bool renamed)
    {
        var name = string.IsNullOrWhiteSpace(item.SaveName) ? "存档" : item.SaveName;
        var body = new StackPanel { Spacing = 8 };
        body.Children.Add(new TextBlock
        {
            Text = $"存档「{name}」已还原",
            FontWeight = Microsoft.UI.Text.FontWeights.SemiBold,
            TextWrapping = TextWrapping.Wrap
        });
        body.Children.Add(new TextBlock
        {
            Text = targetPath,
            IsTextSelectionEnabled = true,
            FontFamily = new Microsoft.UI.Xaml.Media.FontFamily("Consolas"),
            TextWrapping = TextWrapping.Wrap
        });
        if (renamed)
        {
            body.Children.Add(new TextBlock
            {
                Text = "原文件夹已存在，因此还原成了带时间后缀的新文件夹。",
                TextWrapping = TextWrapping.Wrap,
                FontSize = 12,
                Foreground = SecondaryTextBrush()
            });
        }

        var dialog = new ContentDialog
        {
            XamlRoot = XamlRoot,
            Title = "还原成功",
            Content = body,
            CloseButtonText = "知道了"
        };
        await dialog.ShowAsync();
    }

    private static string SafeFolderName(string name)
    {
        var invalid = Path.GetInvalidFileNameChars();
        var chars = name.Trim().Select(ch => invalid.Contains(ch) ? '_' : ch).ToArray();
        var result = new string(chars).Trim('.', ' ');
        return string.IsNullOrWhiteSpace(result) ? "存档" : result;
    }

    private static void MoveDirectory(string source, string target)
    {
        try
        {
            Directory.Move(source, target);
        }
        catch (IOException)
        {
            // 跨盘符时 Directory.Move 会失败，退回复制后删除。
            Directory.CreateDirectory(target);
            CopyDirectoryContents(source, target);
            Directory.Delete(source, recursive: true);
        }
    }

    private static void CopyDirectoryContents(string source, string target)
    {
        Directory.CreateDirectory(target);
        foreach (var dir in Directory.GetDirectories(source, "*", SearchOption.AllDirectories))
        {
            Directory.CreateDirectory(Path.Combine(target, Path.GetRelativePath(source, dir)));
        }
        foreach (var file in Directory.GetFiles(source, "*", SearchOption.AllDirectories))
        {
            var dest = Path.Combine(target, Path.GetRelativePath(source, file));
            Directory.CreateDirectory(Path.GetDirectoryName(dest)!);
            File.Copy(file, dest, overwrite: true);
        }
    }

    private static void TryDeleteDirectory(string path)
    {
        try
        {
            if (Directory.Exists(path))
            {
                Directory.Delete(path, recursive: true);
            }
        }
        catch
        {
            // 临时目录删不掉不影响结果
        }
    }

    private async Task<string?> ResolveRestoreDirAsync(CloudSaveItem item)
    {
        if (FixedSaveDir(item.Game) is { } fixedDir)
        {
            return fixedDir;
        }
        // 我的世界没有固定目录：让用户选择还原目标文件夹。
        var folder = await PickFolderAsync();
        if (folder is null)
        {
            ShowInfo("已取消（我的世界需选择还原目标文件夹）", InfoBarSeverity.Informational);
        }
        return folder;
    }

    /// <summary>还原前的二次确认（默认停在「取消」上，避免误触覆盖）。</summary>
    private async Task<bool> ConfirmRestoreAsync(string destDir)
    {
        var exists = Directory.Exists(destDir);
        var body = new StackPanel { Spacing = 10 };
        body.Children.Add(new TextBlock
        {
            Text = exists ? "将把存档解压到下面这个目录：" : "该目录还不存在，将会自动创建，然后把存档解压到：",
            TextWrapping = TextWrapping.Wrap
        });
        body.Children.Add(new TextBlock
        {
            Text = destDir,
            IsTextSelectionEnabled = true,
            FontFamily = new Microsoft.UI.Xaml.Media.FontFamily("Consolas"),
            TextWrapping = TextWrapping.Wrap
        });
        body.Children.Add(new TextBlock
        {
            Text = "目录内现有的文件和子目录会先被清空，再写入存档，避免新旧存档混在一起。建议先备份现有存档。",
            TextWrapping = TextWrapping.Wrap,
            FontSize = 12,
            Foreground = SecondaryTextBrush()
        });

        var dialog = new ContentDialog
        {
            XamlRoot = XamlRoot,
            Title = "还原存档",
            Content = body,
            PrimaryButtonText = "清空并还原",
            CloseButtonText = "取消",
            DefaultButton = ContentDialogButton.Close
        };
        return await dialog.ShowAsync() == ContentDialogResult.Primary;
    }

    /// <summary>
    /// 清空前的安全闸：拒绝盘根、系统目录、用户主目录本身。
    /// 存档路径可能由别人填在服务端，不能无条件递归删除。
    /// </summary>
    private static bool IsSafeToClear(string dir)
    {
        if (string.IsNullOrWhiteSpace(dir))
        {
            return false;
        }

        string full;
        try
        {
            if (!Path.IsPathFullyQualified(dir))
            {
                return false;
            }

            full = Path.GetFullPath(dir)
                .TrimEnd(Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar);
        }
        catch
        {
            return false;
        }

        var root = (Path.GetPathRoot(full) ?? string.Empty)
            .TrimEnd(Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar);

        // 盘根（C:\）没有可清空的意义，直接拒绝。
        if (full.Length == 0 || string.Equals(full, root, StringComparison.OrdinalIgnoreCase))
        {
            return false;
        }

        foreach (var protectedDir in ProtectedClearTargets())
        {
            if (string.IsNullOrWhiteSpace(protectedDir))
            {
                continue;
            }

            var p = protectedDir.TrimEnd(Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar);
            if (string.Equals(full, p, StringComparison.OrdinalIgnoreCase))
            {
                return false;
            }
        }

        return true;
    }

    /// <summary>不允许被整体清空的系统目录（它们的子目录仍然可以）。</summary>
    private static IEnumerable<string> ProtectedClearTargets()
    {
        yield return Environment.GetFolderPath(Environment.SpecialFolder.Windows);
        yield return Environment.GetFolderPath(Environment.SpecialFolder.System);
        yield return Environment.GetFolderPath(Environment.SpecialFolder.ProgramFiles);
        yield return Environment.GetFolderPath(Environment.SpecialFolder.ProgramFilesX86);
        yield return Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
        yield return Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData);
        yield return Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData);
        yield return Environment.GetFolderPath(Environment.SpecialFolder.CommonApplicationData);
        yield return Environment.GetFolderPath(Environment.SpecialFolder.MyDocuments);
        yield return Environment.GetFolderPath(Environment.SpecialFolder.Desktop);
    }

    /// <summary>清空目录内的全部文件与子目录（保留目录本身），防止新旧存档叠加。</summary>
    private static void ClearDirectoryContents(string dir)
    {
        var info = new DirectoryInfo(dir);
        if (!info.Exists)
        {
            return;
        }
        foreach (var file in info.EnumerateFiles())
        {
            file.Delete();
        }
        foreach (var sub in info.EnumerateDirectories())
        {
            sub.Delete(recursive: true);
        }
    }

    private async Task DownloadToFolderAsync(CloudSaveItem item)
    {
        var folder = await PickFolderAsync();
        if (folder is null)
        {
            return;
        }

        var tempDir = Path.Combine(Path.GetTempPath(), $"eya_dl_{Guid.NewGuid():N}");
        Directory.CreateDirectory(tempDir);
        try
        {
            var (ok, zipPath, msg) = await _service.DownloadFastAsync(
                item.Id, tempDir, new Progress<CloudTransferProgress>(OnTransferProgress));
            if (!ok || string.IsNullOrWhiteSpace(zipPath))
            {
                ShowInfo(msg ?? "下载失败", InfoBarSeverity.Error);
                return;
            }

            var baseName = item.SaveName;
            if (string.IsNullOrWhiteSpace(baseName))
            {
                baseName = item.Name;
            }
            if (!string.IsNullOrWhiteSpace(item.VersionName))
            {
                baseName += $"_{item.VersionName}";
            }
            baseName += $"_{item.SavedAtText.Replace(':', '-').Replace(' ', '_')}";
            baseName = string.Concat(baseName.Split(Path.GetInvalidFileNameChars()));

            var dest = Path.Combine(folder, $"{baseName}.zip");
            var suffix = 1;
            while (File.Exists(dest))
            {
                dest = Path.Combine(folder, $"{baseName} ({suffix++}).zip");
            }
            try
            {
                File.Move(zipPath, dest);
            }
            catch (IOException)
            {
                // 跨盘符 MOVE 会失败，退回复制
                File.Copy(zipPath, dest, overwrite: true);
            }

            ShowInfo($"已下载到：{dest}", InfoBarSeverity.Success);
        }
        catch (Exception ex)
        {
            ShowInfo($"下载失败：{ex.Message}", InfoBarSeverity.Error);
        }
        finally
        {
            TryDeleteDirectory(tempDir);
            HideTransfer();
        }
    }

    // ---------------- 共享 ----------------
    private async void OnShareSelected(object sender, RoutedEventArgs e)
    {
        var ids = MyList.SelectedItems.Cast<CloudSaveItem>().Select(i => i.Id).ToArray();
        if (ids.Length == 0)
        {
            return;
        }
        await ShareAsync(ids);
    }

    /// <summary>共享 / 取消共享（shared: false 即取消）。</summary>
    private async Task ShareAsync(int[] ids, bool shared = true)
    {
        var action = shared ? "共享" : "取消共享";
        try
        {
            var result = await _service.ShareAsync(ids, shared);
            if (result.Ok)
            {
                ShowInfo(shared ? "已共享给所有用户" : "已取消共享", InfoBarSeverity.Success);
                await ReloadAsync();
            }
            else
            {
                ShowInfo(result.Msg ?? $"{action}失败", InfoBarSeverity.Error);
            }
        }
        catch (Exception ex)
        {
            ShowInfo($"{action}失败：{ex.Message}", InfoBarSeverity.Error);
        }
    }

    // ---------------- 备注 ----------------
    private async void OnMenuRemark(object sender, RoutedEventArgs e)
    {
        if (GetMenuItem(sender) is not { } item)
        {
            return;
        }

        var input = new TextBox { Text = item.Remark, AcceptsReturn = false, PlaceholderText = "给这个存档写点备注…" };
        var dialog = new ContentDialog
        {
            Title = "存档备注",
            Content = input,
            PrimaryButtonText = "保存",
            CloseButtonText = "取消",
            DefaultButton = ContentDialogButton.Primary,
            XamlRoot = XamlRoot
        };

        if (await dialog.ShowAsync() != ContentDialogResult.Primary)
        {
            return;
        }

        try
        {
            var result = await _service.SetRemarkAsync(item.Id, input.Text);
            if (result.Ok)
            {
                ShowInfo("备注已保存", InfoBarSeverity.Success);
                await ReloadAsync();
            }
            else
            {
                ShowInfo(result.Msg ?? "保存失败", InfoBarSeverity.Error);
            }
        }
        catch (Exception ex)
        {
            ShowInfo($"保存失败：{ex.Message}", InfoBarSeverity.Error);
        }
    }

    // ---------------- 拖拽上传（仅单个 .zip） ----------------
    private void OnRootDragOver(object sender, DragEventArgs e)
    {
        if (e.DataView.Contains(StandardDataFormats.StorageItems))
        {
            e.AcceptedOperation = DataPackageOperation.Copy;
            if (e.DragUIOverride is not null)
            {
                e.DragUIOverride.Caption = "上传单个 .zip 存档";
                e.DragUIOverride.IsCaptionVisible = true;
            }
        }
    }

    private async void OnRootDrop(object sender, DragEventArgs e)
    {
        if (!e.DataView.Contains(StandardDataFormats.StorageItems))
        {
            return;
        }
        var items = await e.DataView.GetStorageItemsAsync();
        if (items.Count != 1)
        {
            ShowInfo("一次只能拖入一个压缩文件（且不能是文件夹）", InfoBarSeverity.Warning);
            return;
        }
        if (items[0] is not StorageFile file)
        {
            ShowInfo("不能拖入文件夹，请拖入单个 .zip 压缩包", InfoBarSeverity.Warning);
            return;
        }
        if (!file.Name.EndsWith(".zip", StringComparison.OrdinalIgnoreCase))
        {
            ShowInfo("仅支持 .zip 压缩包", InfoBarSeverity.Warning);
            return;
        }

        try
        {
            var result = await _service.UploadAsync(
                _game, file.Path, null, null, "drag", FixedSaveDir(_game),
                new Progress<CloudTransferProgress>(OnTransferProgress));
            if (result.Ok)
            {
                ShowInfo($"上传成功（{GameName(_game)}）", InfoBarSeverity.Success);
                await ReloadAsync();
            }
            else
            {
                ShowInfo(result.Msg ?? "上传失败", InfoBarSeverity.Error);
            }
        }
        catch (Exception ex)
        {
            ShowInfo($"上传失败：{ex.Message}", InfoBarSeverity.Error);
        }
        finally
        {
            HideTransfer();
        }
    }

    // ---------------- 工具 ----------------
    private static async Task<string?> PickFolderAsync()
    {
        var picker = new Windows.Storage.Pickers.FolderPicker();
        picker.FileTypeFilter.Add("*"); // FolderPicker 需要至少一个过滤项
        WinRT.Interop.InitializeWithWindow.Initialize(picker, MainWindow.Hwnd);
        var folder = await picker.PickSingleFolderAsync();
        return folder?.Path;
    }

    private static void TryDelete(string path)
    {
        try
        {
            if (File.Exists(path))
            {
                File.Delete(path);
            }
        }
        catch
        {
            // 忽略临时文件清理失败
        }
    }

    // ---------------- 传输进度 ----------------
    /// <summary>刷新上传/下载进度卡片：阶段、已传/总量、速度、预估剩余时间。</summary>
    private void OnTransferProgress(CloudTransferProgress p)
    {
        TransferPanel.Visibility = Visibility.Visible;
        var total = p.Total;
        var percent = total > 0 ? Math.Clamp(p.Bytes * 100.0 / total, 0, 100) : 0;
        TransferBar.IsIndeterminate = total <= 0;
        TransferBar.Value = percent;

        var text = $"{p.Stage} · {FormatBytes(p.Bytes)}";
        if (total > 0)
        {
            text += $" / {FormatBytes(total)}";
        }
        if (p.BytesPerSecond > 0)
        {
            text += " · " + FormatSpeed(p.BytesPerSecond);
            if (total > p.Bytes)
            {
                text += " · 剩余 " + FormatEta(TimeSpan.FromSeconds((total - p.Bytes) / p.BytesPerSecond));
            }
        }

        TransferText.Text = text;
        TransferPercentText.Text = total > 0 ? $"{percent:0}%" : "···";
    }

    /// <summary>无法计算进度的阶段（打包、解压）显示为不确定进度。</summary>
    private void ShowTransferStage(string stage)
    {
        TransferPanel.Visibility = Visibility.Visible;
        TransferBar.IsIndeterminate = true;
        TransferText.Text = stage;
        TransferPercentText.Text = "···";
    }

    private void HideTransfer() => TransferPanel.Visibility = Visibility.Collapsed;

    private static string FormatBytes(long value) => value switch
    {
        >= 1024L * 1024 * 1024 => $"{value / 1024.0 / 1024 / 1024:0.00} GB",
        >= 1024L * 1024 => $"{value / 1024.0 / 1024:0.0} MB",
        >= 1024 => $"{value / 1024.0:0} KB",
        _ => $"{value} B"
    };

    private static string FormatSpeed(double bytesPerSecond) => bytesPerSecond >= 1024 * 1024
        ? $"{bytesPerSecond / 1024 / 1024:0.0} MB/s"
        : $"{bytesPerSecond / 1024:0} KB/s";

    private static string FormatEta(TimeSpan eta)
    {
        if (eta.TotalSeconds is <= 0 or > 359999)
        {
            return "计算中";
        }
        if (eta.TotalHours >= 1)
        {
            return $"{(int)eta.TotalHours}小时{eta.Minutes}分";
        }
        if (eta.TotalMinutes >= 1)
        {
            return $"{eta.Minutes}分{eta.Seconds}秒";
        }
        return $"{Math.Max(1, eta.Seconds)}秒";
    }

    private void ShowInfo(string message, InfoBarSeverity severity)
    {
        PageInfoBar.Message = message;
        PageInfoBar.Severity = severity;
        PageInfoBar.IsOpen = true;
    }
}