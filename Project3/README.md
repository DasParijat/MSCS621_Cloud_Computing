# Semantic Search NewsAPI - Project 3

## Project description

This Go application accepts natural language requests, retrieves articles from NewsAPI, and uses the local Ollama model `qwen3:4b` to summarize or compare their excerpts. Goroutines and channels process multiple requests concurrently, and SQLite caches results between runs. Kubernetes blocks outbound connections from the model while allowing the application to retrieve news.

The project was developed for MSCS 621N Cloud Computing at Marist University in Fall 2026.

## Search for news articles

After setup, run these PowerShell commands from `Project3`. Change `$query` to your request:

```powershell
$query = 'Find three cybersecurity articles from the past seven days.'
$arguments = ConvertTo-Json -InputObject @('-pretty', '-query', $query) -Compress
$manifest = (Get-Content k8s/news-job.yaml -Raw).Replace("args: ['-queries', '/inputs/queries.json']", "args: $arguments")
kubectl --context kind-project3 -n project3 delete job news-query --ignore-not-found --wait=true
$manifest | kubectl --context kind-project3 apply -f -
kubectl --context kind-project3 -n project3 wait --for=condition=complete job/news-query --timeout=900s
kubectl --context kind-project3 -n project3 logs job/news-query
```

The output includes a summary, article descriptions, and source URLs. Requests support topics, 1 to 30 days, and 1 to 100 articles. Fewer matches or no matches are possible. Wait for an existing search to finish before starting another with these commands. If a Job fails or times out, inspect its logs using the last command.

## Set up the project

Use PowerShell with Docker Desktop running Linux containers, `kind`, and `kubectl` installed. The cluster needs a default storage class and a network plugin that enforces Kubernetes NetworkPolicy. Allow enough resources for the model's 4 GiB memory request and 8 GiB limit. Obtain a NewsAPI key and run all commands from `Project3`. Stop if any setup command fails.

1. Create the cluster if `kind-project3` does not already exist, then create the namespace:

```powershell
kind create cluster --name project3
kubectl --context kind-project3 create namespace project3 --dry-run=client -o yaml | kubectl --context kind-project3 apply -f -
```

2. Create `.env` from the example if needed, and replace its NewsAPI placeholder with your key:

```powershell
Copy-Item .env.example .env
```

Keep an existing `.env` instead of overwriting it. Create the Kubernetes Secret from that file:

```powershell
kubectl --context kind-project3 -n project3 create secret generic newsapi-secret --from-env-file=.env --dry-run=client -o yaml | kubectl --context kind-project3 apply -f -
```

3. Build the application image and load it into the cluster:

```powershell
docker build -f dockerfile -t project3-news:dev .
kind load docker-image project3-news:dev --name project3
```

4. Apply the isolated model deployment, then stop it while downloading the model into its persistent volume:

```powershell
kubectl --context kind-project3 apply -f k8s/ollama.yaml
kubectl --context kind-project3 -n project3 scale deployment/ollama --replicas=0
kubectl --context kind-project3 -n project3 wait --for=delete pod -l app=ollama --timeout=120s
kubectl --context kind-project3 -n project3 delete job ollama-download --ignore-not-found --wait=true
kubectl --context kind-project3 apply -f k8s/ollama-download.yaml
kubectl --context kind-project3 -n project3 wait --for=condition=complete job/ollama-download --timeout=1800s
kubectl --context kind-project3 -n project3 logs job/ollama-download
```

The download Job has internet access and stores `qwen3:4b` in the shared volume. After it completes, remove it and start isolated inference:

```powershell
kubectl --context kind-project3 -n project3 delete job ollama-download --wait=true
kubectl --context kind-project3 -n project3 scale deployment/ollama --replicas=1
kubectl --context kind-project3 -n project3 rollout status deployment/ollama --timeout=120s
powershell -ExecutionPolicy Bypass -File ./scripts/check-model-isolation.ps1
```

Continue only when the isolation check passes. Its control pod must reach the public test addresses and Ollama, while its isolated pod must fail to reach the public addresses. If isolation fails, configure NetworkPolicy enforcement before running searches.

5. Create the input ConfigMap required by the news Job's volume mount:

```powershell
kubectl --context kind-project3 -n project3 create configmap news-inputs --from-file=queries.json=testdata/natural-language-queries.json --dry-run=client -o yaml | kubectl --context kind-project3 apply -f -
```

Setup is complete. Use the search commands above. The model and SQLite cache persist in Kubernetes volumes.

For Jenkins, configure a Pipeline from SCM using this repository, branch `main`, and script path `Project3/Jenkinsfile`. Its Windows agent needs PowerShell, Git, Java, Docker, kind, and kubectl, with access to the same Docker engine and `kind-project3` context. Run with `RUN_KUBERNETES_SMOKE` enabled to execute unit tests, race tests, isolation checks, and live news queries. Jenkins archives the test output and results.
