using System;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using Microsoft.Win32;
using Avalonia.Platform.Storage;
using BackupManager.Services;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;

namespace BackupManager.ViewModels;

public partial class SettingsViewModel : ViewModelBase, IRefreshable
{
    private readonly IConfigStore _config;
    private readonly IResticService _restic;
    private readonly INotificationService _notify;

    [ObservableProperty]
    private string _resticPath = "restic";

    [ObservableProperty]
    private bool _startHidden;

    [ObservableProperty]
    private bool _notificationsEnabled = true;

    [ObservableProperty]
    private bool _startWithOs;

    [ObservableProperty]
    private bool _autoAcceptNewHosts;

    [ObservableProperty]
    private bool _activateDucky;

    [ObservableProperty]
    private string _downloadFolder = "";

    [ObservableProperty]
    private string _status = "";

    [ObservableProperty]
    private string _resticVersion = "";

    public SettingsViewModel(IConfigStore config, IResticService restic, INotificationService notify)
    {
        _config = config;
        _restic = restic;
        _notify = notify;
    }

    public void Refresh()
    {
        var s = _config.Config.Settings;
        ResticPath = s.ResticPath;
        StartHidden = s.StartHidden;
        NotificationsEnabled = s.NotificationsEnabled;
        StartWithOs = s.StartWithOs;
        AutoAcceptNewHosts = s.AutoAcceptNewHosts;
        ActivateDucky = s.ActivateDucky;
        DownloadFolder = s.DownloadFolder ?? "";
        _ = LoadVersionAsync();
    }

    private async System.Threading.Tasks.Task LoadVersionAsync()
    {
        try
        {
            ResticVersion = await _restic.GetResticVersionAsync();
        }
        catch (Exception ex)
        {
            ResticVersion = "Not found: " + ex.Message;
        }
    }

    [RelayCommand]
    private void Save()
    {
        var s = _config.Config.Settings;
        s.ResticPath = string.IsNullOrWhiteSpace(ResticPath) ? "restic" : ResticPath;
        s.StartHidden = StartHidden;
        s.NotificationsEnabled = NotificationsEnabled;
        s.StartWithOs = StartWithOs;
        s.AutoAcceptNewHosts = AutoAcceptNewHosts;
        s.ActivateDucky = ActivateDucky;
        s.DownloadFolder = DownloadFolder;
        _config.Save();
        ApplyAutostart();
        Status = "Settings saved.";
    }

    [RelayCommand]
    private async Task TestAsync()
    {
        Status = "Checking…";
        try
        {
            ResticVersion = await _restic.GetResticVersionAsync();
            Status = "restic works.";
        }
        catch (Exception ex)
        {
            ResticVersion = "";
            Status = "restic not found: " + ex.Message;
        }
    }

    [RelayCommand]
    private async Task PickFolderAsync()
    {
        var window = App.MainWindowRef;
        if (window is null)
            return;
        var folders = await window.StorageProvider.OpenFolderPickerAsync(new FolderPickerOpenOptions
        {
            Title = "Default download folder for pulled copies",
            AllowMultiple = false
        });
        if (folders.Count > 0)
            DownloadFolder = folders[0].Path.LocalPath;
    }

    public string SshFolderPath =>
        Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.UserProfile), ".ssh");

    [RelayCommand]
    private void OpenSshFolder()
    {
        try
        {
            Directory.CreateDirectory(SshFolderPath);
            Process.Start(new ProcessStartInfo
            {
                FileName = SshFolderPath,
                UseShellExecute = true
            });
            Status = "Opened SSH folder.";
        }
        catch (Exception ex)
        {
            Status = "Could not open SSH folder: " + ex.Message;
        }
    }

    private void ApplyAutostart()
    {
        try
        {
            if (RuntimeInformation.IsOSPlatform(OSPlatform.Windows))
            {
                using var key = Registry.CurrentUser.OpenSubKey(
                    @"Software\Microsoft\Windows\CurrentVersion\Run", true);
                if (key is null)
                    return;
                var exe = Environment.ProcessPath ?? "";
                if (StartWithOs)
                {
                    if (!string.IsNullOrEmpty(exe))
                        key.SetValue("BackupManager", exe);
                }
                else
                {
                    key.DeleteValue("BackupManager", false);
                }
                return;
            }

            if (RuntimeInformation.IsOSPlatform(OSPlatform.Linux))
            {
                var autostart = Path.Combine(
                    Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData), "autostart");
                Directory.CreateDirectory(autostart);
                var desktopFile = Path.Combine(autostart, "BackupManager.desktop");
                if (StartWithOs)
                {
                    var exe = Environment.ProcessPath ?? "";
                    File.WriteAllText(desktopFile,
$"[Desktop Entry]\nType=Application\nName=Backup Manager\nExec={exe}\nHidden=false\nX-GNOME-Autostart-enabled=true\n");
                }
                else if (File.Exists(desktopFile))
                {
                    File.Delete(desktopFile);
                }
            }
        }
        catch
        {
            // Autostart is best-effort; ignore failures.
        }
    }
}
