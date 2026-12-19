param([Parameter(Mandatory = $true, Position = 0)][ValidateNotNullOrEmpty()][string]$Query)

$ErrorActionPreference = 'Stop'
$OutputEncoding = New-Object System.Text.UTF8Encoding
if ([string]::IsNullOrWhiteSpace($Query)) { throw 'Provide a natural language news request' }
. "$PSScriptRoot/wait-news-job.ps1"

$template = Get-Content "$PSScriptRoot/../k8s/news-job.yaml" -Raw
$inputArgs = "args: ['-queries', '/inputs/queries.json']"
if (-not $template.Contains($inputArgs)) { throw 'News Job template has unexpected arguments' }
$arguments = ConvertTo-Json -InputObject @('-pretty', '-query', $Query) -Compress
$manifest = $template.Replace($inputArgs, "args: $arguments")

$existing = kubectl --context kind-project3 -n project3 get job news-query --ignore-not-found -o json
if ($LASTEXITCODE -ne 0) { throw 'Could not inspect the existing news Job' }
if ($existing) {
    $state = $existing | ConvertFrom-Json
    $finished = $state.status.conditions | Where-Object { $_.type -in @('Complete', 'Failed') -and $_.status -eq 'True' }
    if (-not $finished) { throw 'A news search is still running, wait for it to finish' }
    kubectl --context kind-project3 -n project3 delete job news-query --wait=true
    if ($LASTEXITCODE -ne 0) { throw 'Could not remove the completed news Job' }
}

$manifest | kubectl --context kind-project3 apply -f -
if ($LASTEXITCODE -ne 0) { throw 'Could not start the news search' }
try {
    Wait-NewsJob
}
finally {
    kubectl --context kind-project3 -n project3 logs job/news-query
    if ($LASTEXITCODE -ne 0) { throw 'Could not retrieve news search output' }
}
