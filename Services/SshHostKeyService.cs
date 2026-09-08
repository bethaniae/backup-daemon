using System.Security.Cryptography;
using System.Text;
using System.Text.RegularExpressions;
using System.Diagnostics;

namespace BackupManager.Services;

public sealed record SshHostKeyPrompt(string Host, string KeyType, string Fingerprint);

public sealed record SshHostKey(string KeyType, string KeyBase64, string Fingerprint);

public class UntrustedHostException : Exception
{
    public UntrustedHostException(string message) : base(message)
    {
    }
}

public interface ISshHostKeyService
{
    Func<SshHostKeyPrompt, Task<bool>>? PromptHandler { get; set; }

    Task EnsureHostTrustedAsync(string location, bool interactive, CancellationToken token = default);
}

public class SshHostKeyService : ISshHostKeyService
{
    private readonly IConfigStore _config;
    private readonly SemaphoreSlim _gate = new(1, 1);
    private readonly HashSet<string> _sessionKnown = new(StringComparer.OrdinalIgnoreCase);

    public Func<SshHostKeyPrompt, Task<bool>>? PromptHandler { get; set; }

    public SshHostKeyService(IConfigStore config)
    {
        _config = config;
    }

    private static string KnownHostsPath => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.UserProfile), ".ssh", "known_hosts");

    public async Task EnsureHostTrustedAsync(string location, bool interactive, CancellationToken token = default)
    {
        if (!TryParseHost(location, out var host))
            return;
        if (IsKnown(host))
            return;
        if (_config.Config.Settings.AutoAcceptNewHosts)
            return;

        await _gate.WaitAsync(token);
        try
        {
            if (IsKnown(host))
                return;

            var keys = await ScanHostAsync(host, token);
            if (keys.Count == 0)
                throw new UntrustedHostException(
                    $"Could not fetch the host key for '{host}' to verify it (host unreachable, or ssh-keyscan is not installed). " +
                    "You can enable \"Automatically trust new SSH hosts\" in Settings to skip this check.");

            var primary = keys.OrderBy(k => KeyTypeRank(k.KeyType)).First();
            if (!interactive)
                throw new UntrustedHostException(
                    $"SSH host '{host}' is not confirmed yet. Open Backup Manager and start the backup manually once " +
                    $"to confirm its fingerprint ({primary.KeyType} {primary.Fingerprint}).");

            var handler = PromptHandler;
            var trusted = handler is not null && await handler(new SshHostKeyPrompt(host, primary.KeyType, primary.Fingerprint));
            if (!trusted)
                throw new UntrustedHostException($"Connection cancelled — SSH host '{host}' was not confirmed.");

            TrustHost(host, keys);
        }
        finally
        {
            _gate.Release();
        }
    }

    public static bool TryParseHost(string? location, out string host)
    {
        host = "";
        if (string.IsNullOrWhiteSpace(location) || !location.StartsWith("sftp:", StringComparison.OrdinalIgnoreCase))
            return false;
        var rest = location[5..];
        if (rest.StartsWith("//"))
            rest = rest[2..];

        string userHost;
        var open = rest.IndexOf('[');
        if (open >= 0)
        {
            var close = rest.IndexOf(']', open);
            if (close < 0)
                return false;
            var next = rest.IndexOfAny([':', '/'], close + 1);
            userHost = next >= 0 ? rest[..next] : rest;
        }
        else
        {
            var end = rest.IndexOfAny([':', '/']);
            userHost = end >= 0 ? rest[..end] : rest;
        }

        var at = userHost.LastIndexOf('@');
        var hostPart = at >= 0 ? userHost[(at + 1)..] : userHost;
        if (hostPart.StartsWith('['))
        {
            var close = hostPart.IndexOf(']');
            if (close < 0)
                return false;
            host = hostPart[1..close];
        }
        else
        {
            host = hostPart;
        }
        return host.Length > 0;
    }

    private bool IsKnown(string host)
    {
        if (_sessionKnown.Contains(host))
            return true;
        try
        {
            var path = KnownHostsPath;
            if (!File.Exists(path))
                return false;
            var candidates = new[] { host, $"[{host}]" };
            foreach (var raw in File.ReadLines(path))
            {
                var line = raw.Trim();
                if (line.Length == 0 || line.StartsWith('#'))
                    continue;
                if (line.StartsWith('@'))
                {
                    var marker = line.IndexOf(' ');
                    if (marker < 0)
                        continue;
                    line = line[(marker + 1)..].TrimStart();
                }
                var sep = line.IndexOf(' ');
                if (sep <= 0)
                    continue;
                var patternField = line[..sep];
                bool negatedMatch = false, matched = false;
                foreach (var rawPattern in patternField.Split(','))
                {
                    var pattern = rawPattern.Trim();
                    if (pattern.Length == 0)
                        continue;
                    var negated = pattern.StartsWith('!');
                    if (negated)
                        pattern = pattern[1..];
                    if (!HostPatternMatches(pattern, candidates))
                        continue;
                    if (negated)
                    {
                        negatedMatch = true;
                        break;
                    }
                    matched = true;
                }
                if (matched && !negatedMatch)
                    return true;
            }
        }
        catch
        {
            return false;
        }
        return false;
    }

    private static bool HostPatternMatches(string pattern, string[] candidates)
    {
        string normalized;
        if (pattern.StartsWith('['))
        {
            var close = pattern.IndexOf(']');
            if (close < 0)
                return false;
            var inner = pattern[1..close];
            var rest = pattern[(close + 1)..];
            if (rest.Length > 0 && (!rest.StartsWith(':') || !int.TryParse(rest[1..], out _)))
                return false;
            normalized = inner;
        }
        else
        {
            normalized = pattern;
        }
        return candidates.Any(c => WildcardEquals(normalized, c));
    }

    private static bool WildcardEquals(string pattern, string value)
    {
        if (pattern.StartsWith("|1|"))
            return HashedPatternMatches(pattern, value);
        if (!pattern.Contains('*') && !pattern.Contains('?'))
            return string.Equals(pattern, value, StringComparison.OrdinalIgnoreCase);
        var sb = new StringBuilder("^");
        foreach (var ch in pattern)
            sb.Append(ch switch
            {
                '*' => ".*",
                '?' => ".",
                _ => Regex.Escape(ch.ToString())
            });
        sb.Append('$');
        return Regex.IsMatch(value, sb.ToString(), RegexOptions.IgnoreCase | RegexOptions.CultureInvariant);
    }

    private static bool HashedPatternMatches(string hashedPattern, string host)
    {
        try
        {
            var parts = hashedPattern.Split('|');
            if (parts.Length < 4)
                return false;
            var salt = Convert.FromBase64String(parts[2]);
            var expected = Convert.FromBase64String(parts[3]);
            var data = Encoding.UTF8.GetBytes(host);
            using var sha1 = new HMACSHA1(salt);
            if (sha1.ComputeHash(data).AsSpan().SequenceEqual(expected))
                return true;
            using var sha256 = new HMACSHA256(salt);
            return sha256.ComputeHash(data).AsSpan().SequenceEqual(expected);
        }
        catch
        {
            return false;
        }
    }

    private static async Task<List<SshHostKey>> ScanHostAsync(string host, CancellationToken token)
    {
        var keys = new List<SshHostKey>();
        try
        {
            using var cts = CancellationTokenSource.CreateLinkedTokenSource(token);
            cts.CancelAfter(TimeSpan.FromSeconds(12));
            var psi = new ProcessStartInfo
            {
                FileName = "ssh-keyscan",
                RedirectStandardOutput = true,
                RedirectStandardError = true,
                UseShellExecute = false,
                CreateNoWindow = true
            };
            psi.ArgumentList.Add("-T");
            psi.ArgumentList.Add("5");
            psi.ArgumentList.Add("-t");
            psi.ArgumentList.Add("ed25519,ecdsa,rsa");
            psi.ArgumentList.Add(host);
            using var proc = Process.Start(psi);
            if (proc is null)
                return keys;
            string output;
            try
            {
                output = await proc.StandardOutput.ReadToEndAsync(cts.Token);
                await proc.WaitForExitAsync(cts.Token);
            }
            catch (OperationCanceledException) when (!token.IsCancellationRequested)
            {
                proc.Kill(true);
                return keys;
            }
            foreach (var raw in output.Split('\n'))
            {
                var line = raw.Trim();
                if (line.Length == 0 || line.StartsWith('#'))
                    continue;
                var parts = line.Split(' ', StringSplitOptions.RemoveEmptyEntries);
                if (parts.Length < 3)
                    continue;
                var keyType = parts[^2];
                var keyBase64 = parts[^1];
                if (!keyType.StartsWith("ssh-") && !keyType.StartsWith("ecdsa-"))
                    continue;
                if (keys.Any(k => k.KeyType == keyType))
                    continue;
                if (ComputeFingerprint(keyBase64) is not { } fingerprint)
                    continue;
                keys.Add(new SshHostKey(keyType, keyBase64, fingerprint));
            }
        }
        catch (OperationCanceledException) when (token.IsCancellationRequested)
        {
            throw;
        }
        catch
        {
        }
        return keys;
    }

    private static string? ComputeFingerprint(string keyBase64)
    {
        try
        {
            var hash = SHA256.HashData(Convert.FromBase64String(keyBase64));
            return "SHA256:" + Convert.ToBase64String(hash).TrimEnd('=');
        }
        catch (FormatException)
        {
            return null;
        }
    }

    private void TrustHost(string host, List<SshHostKey> keys)
    {
        var path = KnownHostsPath;
        Directory.CreateDirectory(Path.GetDirectoryName(path)!);
        File.AppendAllLines(path, keys.Select(k => $"{host} {k.KeyType} {k.KeyBase64}"));
        _sessionKnown.Add(host);
    }

    private static int KeyTypeRank(string keyType) =>
        keyType.StartsWith("ssh-ed25519") ? 0
        : keyType.StartsWith("ecdsa-") ? 1
        : keyType.StartsWith("ssh-rsa") ? 2
        : 3;
}
