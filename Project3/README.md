# NewsAPI Project

This project is a Go-based news search app that accepts natural language requests, uses Ollama to extract search parameters and summarize retrieved excerpts, fetches stories from NewsAPI, and caches articles and query coverage in embedded SQLite when configured. Docker runs the application without requiring a local Go compiler or SQLite installation.

 This project was built for class MSCS 621N Cloud Computing, at Marist University during the Fall 2026 Semester. The original instructions can be found under the docs folder, titled "mscs621fa26Proj1.pdf".


## Architecture
- Go app entrypoint: `main.go`
- Shared models: `models/`
- Core app logic: `newsapi/`
- Unit tests are co-located with their packages (`main_test.go`, `newsapi/*_test.go`); the full-flow SQLite integration test is in `tests/` and runs automatically with a temporary database.
- SQLite storage: `newsapi/sqlite.go`. The direct Docker commands persist `/data/news.db` in `project3-news-data`.

## Concurrency design
The service is designed to process independent news searches in parallel using goroutines and channels.

- Natural language requests pass through a jobs channel to two workers in `processNatural`.
- Each worker performs extraction, cached fetching, and summarization, then sends a result or error with its request ID through the results channel.
- Workers reuse `FetchCachedArticlesWithSource`, and a separate semaphore limits simultaneous Ollama calls.
- Matching queries share a narrow in-process lock; independent NewsAPI calls still overlap.
- SQLite uses WAL, bounded lock waits, unique keys, and short transactions to support separate invocations sharing the same database. Only one database writer commits at a time; no database transaction spans a network request.
- Article updates and query coverage commit together. The file-cache option remains available.

This pattern supports multiple simultaneous users while preserving predictable cache semantics and avoiding accidental data races between independent searches.

## Invocation method
Use the request fan-out helper when running more than one independent search:

```go
requests := []newsapi.Request{
    {Topic: "cloud computing", Days: 7, Limit: 5},
    {Topic: "machine learning", Days: 7, Limit: 3},
    {Topic: "cybersecurity", Days: 3, Limit: 2},
}

resultsCh, errCh := newsapi.ProcessCachedRequests(".newsapi-cache", requests)

for result := range resultsCh {
    fmt.Printf("%s -> %d articles\n", result.Request.Topic, len(result.Articles))
}

for err := range errCh {
    log.Printf("search failed: %v", err)
}
```

For a single natural language query with readable terminal output:

```bash
go run . -pretty -query "Find five cloud computing articles from the past seven days."
```

The natural language interface uses two workers in one process for extraction, fetching, and summarization. The structured request helper above remains available internally for regression paths.

To process multiple natural language strings concurrently, run from `Project3`:

```powershell
go run . -pretty -queries testdata/natural-language-queries.json
```

Docker equivalent, after configuring `.env` as described below:

```powershell
docker build -f dockerfile -t project3-news:dev .
docker run --rm --env-file .env -e OLLAMA_BASE_URL=http://host.docker.internal:11434 -e DATABASE_PATH=/data/news.db -e MONGO_URI= -v project3-news-data:/data -v "./testdata:/inputs:ro" project3-news:dev -pretty -queries /inputs/natural-language-queries.json
```

The read-only mount supplies the query file because the runtime image contains only the executable and its runtime dependencies. The `project3-news-data` volume preserves SQLite data. These Docker commands use Windows Ollama through `host.docker.internal`.

## Prerequisites
- Docker Desktop or Docker Engine for the Docker commands below. Go, a C compiler, and SQLite are downloaded/built inside Docker; no local installation of them is required.
- A NewsAPI key from https://newsapi.org/.
- Windows Ollama running with `qwen3:4b` downloaded for the direct Docker commands below. The Kubernetes route runs its own Ollama server.
- For native source builds only: Go 1.25.0+ and a CGO-compatible C compiler (GCC/MinGW on Windows). Use Docker to avoid this setup.

## 1) Configure environment variables
From `Project3`, create `.env` if it does not already exist:

```powershell
Copy-Item .env.example .env
```

If `.env` already exists, edit it rather than overwriting your API key:

```dotenv
NEWSAPI_API_KEY=your_api_key_here
DATABASE_PATH=./data/news.db
DB_TIMEOUT=10s
OLLAMA_BASE_URL=http://localhost:11434
OLLAMA_MODEL=qwen3:4b
OLLAMA_TIMEOUT=180s
LLM_CONCURRENCY=2
```

Remove the old `MONGO_URI`, `MONGO_DATABASE`, and `MONGO_TEST_URI` entries. Compose sets `DATABASE_PATH=/data/news.db` inside the container and clears a legacy `MONGO_URI` automatically. For native runs, a nonempty `MONGO_URI` without `DATABASE_PATH` produces migration guidance.

`DATABASE_PATH` selects SQLite. Leaving it empty selects the existing JSON file cache. `-cache` controls the file-cache directory only. The application creates the SQLite database/schema on first use. NewsAPI credentials are supplied at runtime and are excluded from the build context.

## 2) Persistent storage and migration
The direct Docker commands mount `project3-news-data` at `/data`, keeping the database, WAL, and shared-memory files together. Compose uses its separate `sqlite-data` volume. Repeated invocations with the same volume reuse its data. Use this on a single Docker host and keep the WAL database on local storage.

The SQLite database starts empty. Existing MongoDB data is not automatically imported or deleted; cached searches refill through NewsAPI. Keep the old Mongo volume if historical data must be recovered. Do not run `docker compose down -v` unless you intend to delete the new SQLite cache.

If an old MongoDB container is still running, stop it explicitly with `docker stop mongodb`. This preserves its volume. For a database backup, stop all application invocations and copy the entire data directory, or use a SQLite-aware backup tool; do not copy only the main file while writers are active.

## 3) Run the app locally or with Docker
Run these commands from `Project3`. Keep Docker Desktop and Windows Ollama running. Build the image once and repeat after code changes:

```powershell
docker build -f dockerfile -t project3-news:dev .
```

This builds the final application image using the lowercase Dockerfile.

Run a natural language request with readable terminal output:

```powershell
docker run --rm --env-file .env -e OLLAMA_BASE_URL=http://host.docker.internal:11434 -e DATABASE_PATH=/data/news.db -e MONGO_URI= -v project3-news-data:/data project3-news:dev -pretty -query "Find three cybersecurity articles from the past seven days."
```

This prints the summary, numbered articles, available descriptions, and source URLs. It loads the API key from `.env`, connects to Windows Ollama, and persists SQLite in `project3-news-data`. Replace the quoted request with your own. Each invocation removes only its temporary container.

For a native run with Go and a C compiler installed:

```powershell
go run . -pretty -query "Find three cybersecurity articles from the past seven days."
```

This uses the local `.env` settings and Windows Ollama at `http://localhost:11434`.

Available options:
- `-query`: one natural language request.
- `-queries`: a JSON file containing an array of natural language strings.
- `-pretty`: readable terminal output. Omit it for JSON Lines output used by Jenkins.
- `-output`: optionally save article JSON files in a directory per request.
- `-cache`: directory used when SQLite is not configured.
- `-db-timeout`: database operation timeout, default `10s`.
- `-api-timeout`: NewsAPI timeout, default `15s`.

Use `-query` or `-queries` without structured search flags. Supported extraction ranges are 1 to 30 days and 1 to 100 articles. Requests for unsupported popularity rankings require clarification. Empty results and fewer matches than requested are possible.

`DB_TIMEOUT` overrides `-db-timeout`. Deprecated `MONGO_TIMEOUT` and `-mongo-timeout` are accepted only when the new timeout setting is absent. `NEWSAPI_TIMEOUT` overrides `-api-timeout`.

## 4) Run multiple requests with Docker
The natural language fixture is an array of request strings. Run the batch with:

```powershell
docker run --rm --env-file .env -e OLLAMA_BASE_URL=http://host.docker.internal:11434 -e DATABASE_PATH=/data/news.db -e MONGO_URI= -v project3-news-data:/data -v "./testdata:/inputs:ro" project3-news:dev -pretty -queries /inputs/natural-language-queries.json
```

This processes requests concurrently and prints each result when it finishes, so their order can differ from the file. One failure does not suppress other results, but a batch containing a failed request exits with a nonzero status.

## 5) Run tests
Run these commands from `Project3`. The release image has no Go compiler, so build the development stage for tests (repeat after code changes):

```powershell
docker build -f dockerfile --target build -t project3-tests .
docker run --rm -e DATABASE_PATH= -e MONGO_URI= project3-tests go test ./... -count=1
docker run --rm -e DATABASE_PATH= -e MONGO_URI= project3-tests go test -race ./... -count=1
```

Tests use mock NewsAPI responses and temporary databases. They require neither your API key nor a database server. The SQLite tests also check concurrent processes, interrupted transactions, lock timeouts, duplicate prevention, and restart persistence.

Run just the cache tests or the complete SQLite flow:

```powershell
docker run --rm -e DATABASE_PATH= -e MONGO_URI= project3-tests go test ./newsapi -run 'Test(FetchCachedArticles|ProcessCachedRequests|SQLite)' -v -count=1
docker run --rm -e DATABASE_PATH= -e MONGO_URI= project3-tests go test ./tests -run TestSQLiteBackedApplicationFlow -v -count=1
```

For native tests with Go and a C compiler installed, set `DATABASE_PATH` and `MONGO_URI` empty, then run `go test ./...`.

### Reproducible fixture cases
The fixture-backed tests use checked-in request/response inputs and expected outputs. They use a fixed cache clock and mocked fetch functions, so they do not require a NewsAPI key, a database server, or network access. Run these commands from `Project3` with `DATABASE_PATH` and `MONGO_URI` unset or empty:

```powershell
go test ./newsapi -run '^TestCacheMissFixture$' -v -count=1
go test ./newsapi -run '^TestCacheHitFixture$' -v -count=1
go test . -run '^TestInvalidBatchFixture$' -v -count=1
go test ./newsapi -run '^TestConcurrentRequestsFixture$' -v -count=1
go test . -run '^TestPrintArticlesGoldenOutput$' -v -count=1
go test ./... -count=1
```

Fixture inputs and expected results are kept together in `newsapi/testdata/cache-case.json`, `newsapi/testdata/concurrent-case.json`, and `testdata/invalid-batch-case.json`. The two CLI output goldens are under `testdata/expected/`. Expected behavior:
- Cache miss: one API fetch; output source is `News API` and the returned title is `Fixture cache article`.
- Cache hit: two identical searches produce sources `News API` then `cache`, with only one API fetch total.
- Invalid batch: the exact validation message is part of `testdata/invalid-batch-case.json`; no fetch is performed.
- Concurrent requests: both fixture requests overlap; normalized results are compared with the expected result in `newsapi/testdata/concurrent-case.json`.
- CLI output: cache-hit and cache-miss text must exactly match their golden files under `testdata/expected/`.

## 6) Custom natural language queries
For a briefing or comparison, change the text passed to `-query`:

```powershell
docker run --rm --env-file .env -e OLLAMA_BASE_URL=http://host.docker.internal:11434 -e DATABASE_PATH=/data/news.db -e MONGO_URI= -v project3-news-data:/data project3-news:dev -pretty -query "Compare the themes in five renewable energy stories from the past seven days."
```

This retrieves excerpts and asks Ollama to compare their themes, with citations mapped to retrieved article URLs. Review relevance and factual accuracy because structural validation cannot establish either.

To save the retrieved articles as JSON while displaying readable results:

```powershell
docker run --rm --env-file .env -e OLLAMA_BASE_URL=http://host.docker.internal:11434 -e DATABASE_PATH=/data/news.db -e MONGO_URI= -v project3-news-data:/data -v "./output:/app/output" project3-news:dev -pretty -query "Find three machine learning articles from the past seven days." -output /app/output
```

This preserves article files under `Project3/output/request_001`. The application checks the cache first and only fetches from NewsAPI when needed. These direct commands use Windows Ollama, while Kubernetes uses the separate in-cluster endpoint `http://ollama:11434`.

## Model network isolation in Kubernetes

`k8s/ollama.yaml` includes a deny-all egress NetworkPolicy for pods labeled `network-role: model-runtime`. This blocks outbound connections, including DNS, while allowing responses to incoming inference requests. The news application retains its NewsAPI access. The policy requires a network plugin that enforces Kubernetes NetworkPolicy. Verify enforcement on your installed cluster rather than assuming support from its name or version. Other policies that allow egress for these pods can override the restriction because Kubernetes combines allowed traffic across policies.

From `Project3`, prepare the model volume and download the model with the inference deployment stopped. Create the `project3` namespace first if it does not exist:

```powershell
kubectl --context kind-project3 create namespace project3 --dry-run=client -o yaml | kubectl --context kind-project3 apply -f -
kubectl --context kind-project3 apply -f k8s/ollama.yaml
kubectl --context kind-project3 -n project3 scale deployment/ollama --replicas=0
kubectl --context kind-project3 -n project3 wait --for=delete pod -l app=ollama --timeout=120s
kubectl --context kind-project3 -n project3 delete job ollama-download --ignore-not-found --wait=true
kubectl --context kind-project3 apply -f k8s/ollama-download.yaml
kubectl --context kind-project3 -n project3 wait --for=condition=complete job/ollama-download --timeout=1800s
kubectl --context kind-project3 -n project3 logs job/ollama-download
```

Stop if any command fails. The download Job has internet access and serves only on its own loopback interface. It writes `qwen3:4b` to the shared model volume without removing the inference policy. Keep inference stopped until the download completes, then remove the download Job and start inference:

```powershell
kubectl --context kind-project3 -n project3 delete job ollama-download --wait=true
kubectl --context kind-project3 -n project3 scale deployment/ollama --replicas=1
kubectl --context kind-project3 -n project3 rollout status deployment/ollama --timeout=120s
./scripts/check-model-isolation.ps1
```

The check runs temporary control and isolated probe pods on the same node as Ollama. The control must reach two public HTTPS addresses and the local Ollama API. The isolated probe must fail to reach those same public addresses. It uses IP literals to avoid mistaking DNS failures for blocked internet connections. Probe TLS certificate verification is disabled only for these connectivity checks, which send no credentials. Failed checks stop the Jenkins smoke test before news queries run. Jenkins archives the output in `model-isolation.txt`. These checks sample enforcement, while the policy blocks all outbound destinations and ports. If they fail, configure a policy-enforcing network plugin and rerun before using inference.

Direct Docker commands elsewhere in this README do not apply this Kubernetes policy. Use the Kubernetes deployment for isolated inference.

## 7) Useful commands
```powershell
docker ps --filter ancestor=project3-news:dev

docker volume inspect project3-news-data

go test ./...

# Docker alternative to go test
docker run --rm -e DATABASE_PATH= -e MONGO_URI= project3-tests go test ./... -count=1
```

## Submission notes
For project submission, build the app for the target architecture you need, and keep the SQLite data volume outside the submitted image. The Dockerfile compiles Go and SQLite in its builder stage and ships only the static executable and HTTPS certificates.

From `Project3`, build an x64 submission image:

```powershell
docker buildx build --platform linux/amd64 --load -f dockerfile -t project3-news:dev .
```

This tags the submission image as `project3-news:dev`, matching the direct Docker commands above.

For measured sizes and build tradeoffs, see [image optimization notes](docker_image_optimization.md).
