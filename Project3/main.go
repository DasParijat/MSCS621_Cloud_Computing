package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"go-mongo-docker/newsapi"
)

var fetchArticles = newsapi.FetchCachedArticlesWithSource

func runApp(args []string) error {
	if err := newsapi.LoadEnvFile(".env"); err != nil {
		log.Printf("warning: could not load .env: %v", err)
	}

	fs := flag.NewFlagSet("newsapp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	outputDir := fs.String("output", "", "folder to save article JSON documents")
	cacheDir := fs.String("cache", ".newsapi-cache", "folder for cached queries")
	naturalQuery := fs.String("query", "", "natural language news request")
	pretty := fs.Bool("pretty", false, "show natural language results as readable terminal text")
	naturalQueries := fs.String("queries", "", "JSON file containing natural language requests")
	verifyResults := fs.String("verify-results", "", "validate saved JSONL results without contacting services")
	acceptance := fs.String("acceptance", "testdata/natural-language-acceptance.json", "expected search parameters for result validation")
	apiTimeout := fs.Duration("api-timeout", 15*time.Second, "timeout for NewsAPI requests")
	dbTimeout := fs.Duration("db-timeout", 10*time.Second, "timeout for database cache operations")
	legacyTimeout := fs.Duration("mongo-timeout", 10*time.Second, "deprecated alias for db-timeout")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if *verifyResults != "" {
		return verifyResultsFile(*naturalQueries, *verifyResults, *acceptance)
	}

	if val := strings.TrimSpace(os.Getenv("NEWSAPI_TIMEOUT")); val != "" {
		d, err := time.ParseDuration(val)
		if err != nil {
			return fmt.Errorf("invalid NEWSAPI_TIMEOUT %q: %w", val, err)
		}
		apiTimeout = &d
	}
	explicitDBTimeout := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "db-timeout" {
			explicitDBTimeout = true
		}
	})
	if !explicitDBTimeout {
		*dbTimeout = *legacyTimeout
	}
	timeoutName := "DB_TIMEOUT"
	val := strings.TrimSpace(os.Getenv(timeoutName))
	if val == "" && !explicitDBTimeout {
		timeoutName = "MONGO_TIMEOUT"
		val = strings.TrimSpace(os.Getenv(timeoutName))
	}
	if val != "" {
		d, err := time.ParseDuration(val)
		if err != nil {
			return fmt.Errorf("invalid %s %q: %w", timeoutName, val, err)
		}
		dbTimeout = &d
	}

	request := newsapi.Request{
		APIKey:    strings.TrimSpace(os.Getenv("NEWSAPI_API_KEY")),
		Timeout:   *apiTimeout,
		DBTimeout: *dbTimeout,
	}

	return runNaturalCLI(fs, *naturalQuery, *naturalQueries, *cacheDir, *outputDir, request, *pretty)
}

func readBatch(path string, defaults newsapi.Request) ([]newsapi.Request, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var entries []struct {
		Topic    string `json:"topic"`
		Days     int    `json:"days"`
		Articles int    `json:"articles"`
		Country  string `json:"country"`
	}
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&entries); err != nil {
		return nil, fmt.Errorf("read batch: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("batch must contain one JSON array")
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("batch must contain at least one search")
	}
	requests := make([]newsapi.Request, len(entries))
	for i, entry := range entries {
		if strings.TrimSpace(entry.Topic) == "" || entry.Days < 1 || entry.Articles < 1 {
			return nil, fmt.Errorf("batch search %d requires a topic, days >= 1, and articles >= 1", i+1)
		}
		req := defaults
		req.Topic, req.Days, req.Limit = entry.Topic, entry.Days, entry.Articles
		if entry.Country != "" {
			req.Country = entry.Country
		}
		requests[i] = req
	}
	return requests, nil
}

func printArticles(w io.Writer, items []newsapi.Article, requested int, fromAPI bool) {
	fmt.Fprintf(w, "Fetched %d of %d requested article(s)\n", len(items), requested)
	source := "cache"
	if fromAPI {
		source = "News API"
	}
	fmt.Fprintf(w, "Results: %s\n", source)
	if len(items) < requested {
		fmt.Fprintf(w, "Only %d of %d requested article(s) were available.\n", len(items), requested)
	}
	if len(items) == 0 {
		fmt.Fprintln(w, "No articles returned for this query.")
		return
	}

	for i, item := range items {
		title := item.Title
		if title == "" {
			title = "(untitled)"
		}
		fmt.Fprintf(w, "\n%d. %s\n", i+1, title)
		if item.Source.Name != "" {
			fmt.Fprintf(w, "   Source: %s\n", item.Source.Name)
		}
		if item.Author != "" {
			fmt.Fprintf(w, "   Author: %s\n", item.Author)
		}
		if item.PublishedAt != nil {
			fmt.Fprintf(w, "   Published: %s\n", item.PublishedAt.Format("2006-01-02 15:04 MST"))
		}
		if item.Description != "" {
			fmt.Fprintf(w, "   Description: %s\n", item.Description)
		}
		if item.URL != "" {
			fmt.Fprintf(w, "   URL: %s\n", item.URL)
		}
	}
}

func main() {
	if err := runApp(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
