using System.Text.Json.Serialization;

namespace BackupManager.Models.Restic;

public class CommitCheckStatus
{

    [JsonPropertyName("percent_done")]
    public float PercentDone { get; init; }

    [JsonPropertyName("total_files")]
    public int TotalFiles { get; init; }

    [JsonPropertyName("files_done")]
    public int FilesDone { get; init; }

    [JsonPropertyName("total_bytes")]
    public int TotalBytes { get; init; }

    [JsonPropertyName("bytes_done")]
    public int BytesDone { get; init; }

}
