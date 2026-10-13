namespace BackupManager.Models.Dashboard;

public static class DashboardState 
{
    
    public const string Default  = "Welcome to backup manager.";
    public const string Stale    = "Stale state. Refreshing...";
    public const string UpToDate = "All the date is up-to-date";
    public const string Errored  = "Last sync failed. Please refresh.";

}
