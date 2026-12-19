param([string]$Context = 'kind-project3')

$ErrorActionPreference = 'Stop'
$runtime = kubectl --context $Context -n project3 get pods -l app=ollama -o json | ConvertFrom-Json
if ($LASTEXITCODE -ne 0 -or $runtime.items.Count -ne 1) { throw 'Expected one Ollama pod' }
$pod = $runtime.items[0]
if ($pod.metadata.labels.'network-role' -ne 'model-runtime' -or -not $pod.spec.nodeName) { throw 'Ollama is missing its isolation label or node' }
$policy = kubectl --context $Context -n project3 get networkpolicy ollama-deny-egress -o json | ConvertFrom-Json
if ($LASTEXITCODE -ne 0 -or $policy.spec.podSelector.matchLabels.'network-role' -ne 'model-runtime' -or 'Egress' -notin $policy.spec.policyTypes -or $policy.spec.egress.Count -gt 0) { throw 'Expected the model deny-all egress policy' }

$probe = @'
sleep 5
for host in 1.1.1.1 1.0.0.1
do
    connected=false
    if curl --noproxy '*' --insecure --silent --output /dev/null --connect-timeout 5 --max-time 8 "https://$host"
    then
        connected=true
    fi
    echo "$host:443 connected=$connected mode=$1"
    if [ "$1" = blocked ] && [ "$connected" = true ]
    then
        exit 1
    fi
    if [ "$1" = control ] && [ "$connected" = false ]
    then
        exit 1
    fi
done
if [ "$1" = control ]
then
    curl --noproxy '*' --fail --silent --show-error --connect-timeout 5 --max-time 8 http://ollama:11434/api/tags
    echo 'Ollama remains reachable from application pods'
fi
'@
$probe = $probe.Replace("`r", '')

foreach ($mode in @('control', 'blocked')) {
    $name = 'model-network-' + $mode + '-' + [guid]::NewGuid().ToString('N').Substring(0, 8)
    $role = 'network-control'
    if ($mode -eq 'blocked') { $role = 'model-runtime' }
    $manifest = @{
        apiVersion = 'v1'
        kind = 'Pod'
        metadata = @{ name = $name
            namespace = 'project3'
            labels = @{ 'network-role' = $role }
        }
        spec = @{ nodeName = $pod.spec.nodeName
            restartPolicy = 'Never'
            containers = @(@{ name = 'probe'
                image = 'curlimages/curl:8.12.1'
                command = @('/bin/sh', '-ec', $probe, 'probe', $mode)
            })
        }
    } | ConvertTo-Json -Depth 10 -Compress
    try {
        $manifest | kubectl --context $Context -n project3 create -f -
        if ($LASTEXITCODE -ne 0) { throw 'Could not create network probe' }
        $deadline = (Get-Date).AddMinutes(3)
        do {
            $state = kubectl --context $Context -n project3 get pod $name -o json | ConvertFrom-Json
            if ($LASTEXITCODE -ne 0) { throw 'Could not inspect network probe' }
            if ($state.status.phase -in @('Succeeded', 'Failed')) { break }
            Start-Sleep -Seconds 2
        } while ((Get-Date) -lt $deadline)
        kubectl --context $Context -n project3 logs $name
        if ($LASTEXITCODE -ne 0 -or $state.status.phase -ne 'Succeeded') { throw "Model isolation $mode probe failed or timed out" }
    }
    finally {
        kubectl --context $Context -n project3 delete pod $name --ignore-not-found --wait=false
    }
}
'Model outbound isolation checks passed.'
