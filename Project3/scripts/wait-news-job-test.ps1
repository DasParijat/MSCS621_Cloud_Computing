$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/wait-news-job.ps1"

function kubectl {
    $global:LASTEXITCODE = 0
    $script:polls++
    $index = [Math]::Min($script:polls - 1, $script:states.Count - 1)
    return $script:states[$index]
}

foreach ($condition in @('Failed', 'FailureTarget')) {
    $script:polls = 0
    $script:states = @('{"status":{"conditions":[{"type":"' + $condition + '","status":"True"}]}}')
    $failure = $null
    try { Wait-NewsJob -TimeoutSeconds 30 -PollSeconds 0 }
    catch { $failure = $_.Exception.Message }
    if ($failure -notlike 'News Job failed*' -or $script:polls -ne 1) { throw "$condition was not detected immediately" }
}

$script:polls = 0
$script:states = @('{"status":{}}', '{"status":{"conditions":[{"type":"Complete","status":"True"}]}}')
Wait-NewsJob -TimeoutSeconds 30 -PollSeconds 0
if ($script:polls -ne 2) { throw 'Pending Job did not reach completion' }

$script:polls = 0
$script:states = @('{"status":{"conditions":[{"type":"Failed","status":"False"}]}}')
$failure = $null
try { Wait-NewsJob -TimeoutSeconds 0 -PollSeconds 0 }
catch { $failure = $_.Exception.Message }
if ($failure -notlike 'News Job timed out*') { throw 'Pending Job did not respect the deadline' }

'Job wait regression tests passed.'
