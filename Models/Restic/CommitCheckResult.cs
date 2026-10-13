using System.Text.Json.Serialization;

namespace BackupManager.Models.Restic;

public class CommitCheckResult
{

    [JsonPropertyName("files_new")]
    public int FilesNew { get; init; }

    [JsonPropertyName("files_changed")]
    public int FilesChanged { get; init; }

    [JsonPropertyName("files_unmodified")]
    public int FilesUnmodified { get; init; }

    [JsonPropertyName("dirs_new")]
    public int DirsNew { get; init; }

    [JsonPropertyName("dirs_changed")]
    public int DirChanged { get; init; }

    [JsonPropertyName("dirs_unmodified")]
    public int DirsUnmodified { get; init; }

}
