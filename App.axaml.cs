using System;
using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.ApplicationLifetimes;
using Avalonia.Markup.Xaml;
using Avalonia.Threading;
using BackupManager.Services;
using BackupManager.ViewModels;
using BackupManager.Views;
using Microsoft.Extensions.DependencyInjection;

namespace BackupManager;

public partial class App : Application
{
    public static IServiceProvider Services { get; private set; } = null!;
    public static MainWindow? MainWindowRef { get; set; }
    public static bool TrayAvailable { get; private set; }

    public override void Initialize()
    {
        AvaloniaXamlLoader.Load(this);
    }

    public override void OnFrameworkInitializationCompleted()
    {
        var services = new ServiceCollection();
        services.AddSingleton<IConfigStore, JsonConfigStore>();
        services.AddSingleton<ISshHostKeyService, SshHostKeyService>();
        services.AddSingleton<IResticService, ResticService>();
        services.AddSingleton<INotificationService, NotificationService>();
        services.AddSingleton<ISchedulerService, SchedulerService>();
        services.AddSingleton<AppState>();
        services.AddSingleton<MainViewModel>();
        services.AddTransient<DashboardViewModel>();
        services.AddTransient<RepositoriesViewModel>();
        services.AddTransient<SnapshotsViewModel>();
        services.AddTransient<SettingsViewModel>();
        Services = services.BuildServiceProvider();

        var config = Services.GetRequiredService<IConfigStore>();
        config.Load();

        var sshKeys = Services.GetRequiredService<ISshHostKeyService>();
        sshKeys.PromptHandler = ShowHostKeyPromptAsync;

        var main = Services.GetRequiredService<MainViewModel>();
        DataContext = main;

        if (ApplicationLifetime is IClassicDesktopStyleApplicationLifetime desktop)
        {
            desktop.ShutdownMode = ShutdownMode.OnExplicitShutdown;
            var window = new MainWindow { DataContext = main };
            MainWindowRef = window;
            desktop.MainWindow = window;
            window.Closing += (_, e) =>
            {
                // The GUI is a detachable view. Unless an explicit quit was requested,
                // closing it returns to the tray instead of terminating the app.
                if (main.ForceClose)
                    return;
                if (!TrayAvailable)
                {
                    // No tray to return to: quitting is the only sane option.
                    main.ForceClose = true;
                    desktop.Shutdown();
                    return;
                }
                e.Cancel = true;
                window.Hide();
            };
        }

        TryCreateTrayIcon(main);

        var scheduler = Services.GetRequiredService<ISchedulerService>();
        scheduler.Start();

        if (OperatingSystem.IsWindows())
        {
            try { Services.GetRequiredService<INotificationService>().Register(); }
            catch { }
        }

        base.OnFrameworkInitializationCompleted();

        // The tray icon is the persistent host. The window is shown on startup only
        // when there is no tray to interact with and the user didn't ask for a
        // tray-only launch (either explicitly, or via auto-start on login).
        if (!TrayAvailable || (!main.StartHidden && !config.Config.Settings.StartWithOs))
            MainWindowRef?.Show();
    }

    private static Task<bool> ShowHostKeyPromptAsync(SshHostKeyPrompt prompt)
    {
        if (Dispatcher.UIThread.CheckAccess())
            return HostKeyWindow.ShowAsync(prompt);
        var tcs = new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously);
        _ = Dispatcher.UIThread.InvokeAsync(async () =>
        {
            try
            {
                tcs.TrySetResult(await HostKeyWindow.ShowAsync(prompt));
            }
            catch (Exception ex)
            {
                tcs.TrySetException(ex);
            }
        });
        return tcs.Task;
    }

    private void TryCreateTrayIcon(MainViewModel main)
    {
        try
        {
            var menu = new NativeMenu();
            menu.Add(new NativeMenuItem { Header = "Open Dashboard", Command = main.ShowWindowCommand });
            menu.Add(new NativeMenuItem { Header = "Sync new data now", Command = main.SyncNowCommand });
            menu.Add(new NativeMenuItemSeparator());
            menu.Add(new NativeMenuItem { Header = "Pause / resume schedule", Command = main.TogglePauseCommand });
            menu.Add(new NativeMenuItemSeparator());
            menu.Add(new NativeMenuItem { Header = "Quit", Command = main.ExitCommand });

            var iconUri = new Uri("avares://BackupManager/Assets/logo.ico", UriKind.Absolute);
            using var iconStream = Avalonia.Platform.AssetLoader.Open(iconUri);
            var tray = new TrayIcon
            {
                Icon = new WindowIcon(iconStream),
                ToolTipText = "Backup Manager",
                Menu = menu,
                Command = main.ShowWindowCommand
            };
            var icons = new TrayIcons();
            icons.Add(tray);
            SetValue(TrayIcon.IconsProperty, icons);
            TrayAvailable = true;
        }
        catch
        {
            // Tray is optional (e.g. some Wayland compositors). The window stays the primary surface.
        }
    }
}
