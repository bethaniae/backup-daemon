using Avalonia.Controls;
using Avalonia.Interactivity;
using BackupManager.Services;

namespace BackupManager.Views;

public partial class HostKeyWindow : Window
{
    private bool _trusted;

    public HostKeyWindow()
    {
        InitializeComponent();
    }

    public HostKeyWindow(SshHostKeyPrompt prompt) : this()
    {
        Title = $"Confirm SSH host '{prompt.Host}'";
        PartMessage.Text =
            $"The authenticity of host '{prompt.Host}' can't be established. " +
            "It is not present in your known_hosts file yet. Do you want to trust this host and continue?";
        PartFingerprint.Text = $"{prompt.KeyType}  {prompt.Fingerprint}";
    }

    public static async Task<bool> ShowAsync(SshHostKeyPrompt prompt)
    {
        var dialog = new HostKeyWindow(prompt);
        var owner = App.MainWindowRef;
        if (owner is { IsVisible: true })
            return await dialog.ShowDialog<bool>(owner);

        var tcs = new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously);
        dialog.Closed += (_, _) => tcs.TrySetResult(dialog._trusted);
        dialog.Show();
        dialog.Activate();
        return await tcs.Task;
    }

    private void OnTrustClick(object? sender, RoutedEventArgs e)
    {
        _trusted = true;
        Close(true);
    }

    private void OnCancelClick(object? sender, RoutedEventArgs e) => Close(false);
}
