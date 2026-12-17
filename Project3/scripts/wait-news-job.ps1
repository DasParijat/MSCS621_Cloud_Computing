function Wait-NewsJob {
    param([int]$TimeoutSeconds = 900, [int]$PollSeconds = 5)

    $deadline = [DateTime]::UtcNow.AddSeconds($TimeoutSeconds)
    while ($true) {
        $jobJson = kubectl --context kind-project3 -n project3 get job news-query -o json --request-timeout=15s
        if ($LASTEXITCODE -ne 0) { throw 'News Job status lookup failed' }
        $jobState = $jobJson | ConvertFrom-Json
        $conditions = @($jobState.status.conditions | Where-Object { $_.status -eq 'True' })
        if ($conditions.type -contains 'Failed' -or $conditions.type -contains 'FailureTarget') {
            throw 'News Job failed, inspect news-job-log.txt and news-job-status.txt'
        }
        if ($conditions.type -contains 'Complete') { return }
        if ([DateTime]::UtcNow -ge $deadline) { throw 'News Job timed out before completion' }
        Start-Sleep -Seconds $PollSeconds
    }
}
