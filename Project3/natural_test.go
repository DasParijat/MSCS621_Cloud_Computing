package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go-mongo-docker/newsapi"
)

func TestNaturalInput(t *testing.T) {
	for _, input := range []string{`[]`, `null`, `[" "]`, `[1]`, `["ok"] []`, `{`, `["ok", ""]`} {
		path := filepath.Join(t.TempDir(), "queries.json")
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readNaturalInput("", path); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
	queries, err := readNaturalInput("", "testdata/natural-language-queries.json")
	if err != nil || len(queries) != 3 {
		t.Fatalf("fixture: %v, %v", queries, err)
	}
	for _, args := range [][]string{{"-query", ""}, {"-queries", "missing.json"}, {"-query", "x", "-topic", "x"}, {"-query", "x", "-queries", ""}} {
		if err := runApp(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestExplicitSearchConstraints(t *testing.T) {
	for _, test := range []struct {
		query string
		days  int
		count int
		valid bool
	}{
		{"Find five renewable energy stories from the past seven days.", 7, 5, true},
		{"Find five renewable energy stories from the past seven days.", 7, 3, false},
		{"Find 5 renewable energy stories from the past 7 days.", 7, 3, false},
		{"Find twenty-five renewable energy articles from the last two days.", 2, 25, true},
		{"Show two cybersecurity stories from today.", 2, 2, false},
		{"Find five renewable energy stories this week.", 3, 5, true},
		{"Find five renewable energy stories this week.", 1, 5, false},
		{"Find two articles from the past one week.", 7, 2, true},
	} {
		now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		err := validateExplicitSearch(test.query, now, searchParameters{Topic: "news", Days: test.days, Articles: test.count})
		if (err == nil) != test.valid {
			t.Errorf("%s: days %d, count %d: %v", test.query, test.days, test.count, err)
		}
	}
	for _, day := range []int{14, 20} {
		now := time.Date(2026, 12, day, 12, 0, 0, 0, time.UTC)
		err := validateExplicitSearch("Find five stories this week.", now, searchParameters{Days: day - 13, Articles: 5})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestExtractionRejectsContradictionsBeforeFetching(t *testing.T) {
	modelCalls := 0
	client := testModel(t, func(w http.ResponseWriter, r *http.Request) {
		modelCalls++
		modelReply(w, `{"topic":"renewable energy","days":7,"articles":3}`)
	})
	old := fetchArticles
	t.Cleanup(func() { fetchArticles = old })
	fetchArticles = func(string, newsapi.Request) ([]newsapi.Article, bool, error) {
		t.Error("invalid extraction reached NewsAPI")
		return nil, false, nil
	}
	for _, query := range []string{"Find five renewable energy stories from the past seven days.", "What are the top five renewable energy stories this week?"} {
		result := <-processNatural(context.Background(), []string{query}, client, newsapi.Request{}, "")
		if result.Error == "" {
			t.Errorf("accepted %s", query)
		}
		if strings.Contains(query, "top") && result.Search.Clarification == "" {
			t.Error("unsupported ranking did not ask for clarification")
		}
	}
	if modelCalls != 1 {
		t.Fatalf("ranking should be rejected before calling model: calls %d", modelCalls)
	}
}

func testModel(t *testing.T, handler http.HandlerFunc) *modelClient {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &modelClient{server.URL, "fixture", time.Second, server.Client(), make(chan struct{}, 2), func() time.Time {
		return time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	}}
}

func modelReply(w http.ResponseWriter, content string) {
	json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": content}})
}

func TestExtractionValidation(t *testing.T) {
	for _, content := range []string{
		`{"topic":"cloud computing","days":2,"articles":3,"clarification":""}`,
		`{"topic":"","days":2,"articles":3}`, `{"topic":"x","days":0,"articles":3}`,
		`{"topic":"x","days":31,"articles":3}`, `{"topic":"x","days":1,"articles":101}`,
		`{"topic":"x","days":1,"articles":0}`, `{"topic":"x","days":1,"articles":[]}`,
		`{"topic":"x","days":1,"articles":1,"extra":true}`, `not json`,
		`{"topic":"x","days":1,"articles":1} {}`, `{"clarification":"Which ranking?"}`,
	} {
		t.Run(content, func(t *testing.T) {
			client := testModel(t, func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Format   map[string]any `json:"format"`
					Messages []struct {
						Content string `json:"content"`
					} `json:"messages"`
				}
				json.NewDecoder(r.Body).Decode(&body)
				if r.URL.Path != "/api/chat" || body.Format["type"] != "object" || !strings.Contains(body.Messages[0].Content, "2026-12-14") || !strings.Contains(body.Messages[0].Content, "UTC") {
					t.Error("missing schema, date, timezone, or endpoint")
				}
				modelReply(w, content)
			})
			search, err := client.extract(context.Background(), "Find three cloud computing articles from the past two days.")
			valid := strings.Contains(content, "cloud computing")
			if (err == nil) != valid {
				t.Fatalf("search %+v, error %v", search, err)
			}
		})
	}
}

func TestModelTransportFailures(t *testing.T) {
	for _, mode := range []string{"unavailable", "rate limit", "invalid envelope", "oversize", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			client := testModel(t, func(w http.ResponseWriter, r *http.Request) {
				switch mode {
				case "unavailable":
					w.WriteHeader(404)
				case "rate limit":
					w.WriteHeader(429)
				case "invalid envelope":
					fmt.Fprint(w, "{")
				case "oversize":
					fmt.Fprint(w, strings.Repeat("x", 1048577))
				}
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "canceled" {
				cancel()
			}
			if _, err := client.extract(ctx, "x"); err == nil {
				t.Fatal("accepted failed response")
			}
		})
	}
}

func TestNaturalWorkersOverlapAndRetainFailures(t *testing.T) {
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	client := testModel(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		if body.Messages[1].Content == "bad" {
			modelReply(w, `{}`)
			return
		}
		modelReply(w, `{"topic":"cloud computing","days":2,"articles":3}`)
	})
	old := fetchArticles
	t.Cleanup(func() { fetchArticles = old })
	fetchArticles = func(_ string, req newsapi.Request) ([]newsapi.Article, bool, error) {
		if req.Topic != "cloud computing" || req.Days != 2 || req.Limit != 3 {
			t.Error("validated parameters not passed to existing fetch path")
		}
		return nil, true, nil
	}
	results := processNatural(context.Background(), []string{"ok", "bad"}, client, newsapi.Request{}, t.TempDir())
	for range 2 {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("model requests did not overlap")
		}
	}
	unblock()
	got := make(map[string]naturalResult)
	for result := range results {
		got[result.ID] = result
	}
	if len(got) != 2 || got["request_001"].Error != "" || !got["request_001"].FromAPI || got["request_002"].Error == "" {
		t.Fatalf("unexpected outcomes: %+v", got)
	}
}

func TestSummaryGrounding(t *testing.T) {
	for _, source := range []string{"article_001", "article_999", "https://invented.example/story"} {
		client := testModel(t, func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			if !strings.Contains(body.Messages[1].Content, "Retrieved title") || strings.Contains(body.Messages[1].Content, "private-key") {
				t.Error("missing retrieved records or leaked API key")
			}
			modelReply(w, fmt.Sprintf(`{"summary":"A short excerpt summary.","source_ids":[%q]}`, source))
		})
		_, urls, err := client.summarize(context.Background(), "summarize", []newsapi.Article{{Title: "Retrieved title", URL: "https://news.example/story?original=1&value=%2F"}})
		if source == "article_001" && (len(urls) != 1 || urls[0] != "https://news.example/story?original=1&value=%2F") {
			t.Errorf("original URL was changed: %v", urls)
		}
		if (err == nil) != (source == "article_001") {
			t.Errorf("source %s: %v", source, err)
		}
	}
}

func TestModelDeadlineAndConfiguration(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	client := testModel(t, func(w http.ResponseWriter, r *http.Request) {
		<-release
	})
	client.timeout = 20 * time.Millisecond
	if _, err := client.extract(context.Background(), "x"); err == nil {
		t.Fatal("stalled request did not time out")
	}
	for name, value := range map[string]string{"OLLAMA_BASE_URL": "file:///tmp/model", "OLLAMA_TIMEOUT": "0s", "LLM_CONCURRENCY": "0"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("OLLAMA_BASE_URL", "http://localhost:11434")
			t.Setenv("OLLAMA_TIMEOUT", "1s")
			t.Setenv("LLM_CONCURRENCY", "2")
			t.Setenv(name, value)
			if _, err := newModelClient(); err == nil {
				t.Fatal("accepted invalid configuration")
			}
		})
	}
}

type newsTransport struct{ target *url.URL }

func (transport newsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	copy := req.Clone(req.Context())
	copy.URL.Scheme, copy.URL.Host = transport.target.Scheme, transport.target.Host
	return http.DefaultTransport.RoundTrip(copy)
}

func TestNaturalPipelineUsesSQLiteAndHandlesFailures(t *testing.T) {
	for _, mode := range []string{"success", "empty", "rate limit", "summary failure"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("DATABASE_PATH", filepath.Join(t.TempDir(), "news.db"))
			t.Setenv("MONGO_URI", "")
			newsCalls := 0
			news := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				newsCalls++
				if r.URL.Path != "/v2/everything" || r.URL.Query().Get("q") != "cloud computing" {
					t.Error("unexpected NewsAPI operation")
				}
				if mode == "rate limit" {
					w.WriteHeader(429)
					return
				}
				items := []newsapi.Article{}
				if mode != "empty" {
					now := time.Now().UTC()
					items = append(items, newsapi.Article{Title: "Retrieved title", Description: "An excerpt", URL: "https://news.example/story", PublishedAt: &now})
				}
				json.NewEncoder(w).Encode(map[string]any{"status": "ok", "totalResults": len(items), "articles": items})
			}))
			defer news.Close()
			target, _ := url.Parse(news.URL)
			client := testModel(t, func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Messages []struct {
						Content string `json:"content"`
					} `json:"messages"`
				}
				json.NewDecoder(r.Body).Decode(&body)
				if strings.Contains(body.Messages[0].Content, "Extract search") {
					modelReply(w, `{"topic":"cloud computing","days":2,"articles":3}`)
					return
				}
				if strings.Contains(body.Messages[1].Content, "private-key") {
					t.Error("NewsAPI credential leaked to model")
				}
				if mode == "summary failure" {
					w.WriteHeader(503)
					return
				}
				modelReply(w, `{"summary":"A short excerpt summary.","source_ids":["article_001"]}`)
			})
			defaults := newsapi.Request{APIKey: "private-key", HTTPClient: &http.Client{Transport: newsTransport{target}}}
			query := []string{"Find three cloud computing articles from the past two days."}
			result := <-processNatural(context.Background(), query, client, defaults, "")
			failed := mode == "rate limit" || mode == "summary failure"
			if (result.Error != "") != failed {
				t.Fatalf("unexpected outcome: %+v", result)
			}
			if mode == "summary failure" && len(result.Articles) != 1 {
				t.Fatal("lost retrieved articles after summary failure")
			}
			if mode == "success" {
				if result.Summary == "" || len(result.Sources) != 1 || !result.FromAPI {
					t.Fatalf("incomplete result: %+v", result)
				}
				cached := <-processNatural(context.Background(), query, client, defaults, "")
				if cached.Error != "" || cached.FromAPI || newsCalls != 1 {
					t.Fatalf("cache not reused: %+v, calls %d", cached, newsCalls)
				}
			}
		})
	}
}

func TestNaturalCLIFailureReturnsErrorAndSavesSuccessfulRequests(t *testing.T) {
	client := testModel(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if body.Messages[1].Content == "bad" {
			w.WriteHeader(404)
			return
		}
		modelReply(w, `{"topic":"cloud computing","days":2,"articles":3}`)
	})
	t.Setenv("OLLAMA_BASE_URL", client.baseURL)
	t.Setenv("OLLAMA_TIMEOUT", "1s")
	t.Setenv("LLM_CONCURRENCY", "1")
	old := fetchArticles
	t.Cleanup(func() { fetchArticles = old })
	fetchArticles = func(string, newsapi.Request) ([]newsapi.Article, bool, error) { return nil, false, nil }
	dir := t.TempDir()
	path := filepath.Join(dir, "queries.json")
	if err := os.WriteFile(path, []byte(`["ok","bad","ok again"]`), 0600); err != nil {
		t.Fatal(err)
	}
	err := runApp([]string{"-queries", path, "-output", dir})
	if err == nil || !strings.Contains(err.Error(), "request_002") {
		t.Fatalf("missing failed request identity: %v", err)
	}
	for _, id := range []string{"request_001", "request_003"} {
		if _, err := os.Stat(filepath.Join(dir, id, "articles.json")); err != nil {
			t.Fatal(err)
		}
	}
}
