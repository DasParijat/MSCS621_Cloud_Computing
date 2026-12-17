package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"go-mongo-docker/newsapi"
)

type naturalResult struct {
	ID       string            `json:"id"`
	Query    string            `json:"query"`
	Search   searchParameters  `json:"search"`
	Articles []newsapi.Article `json:"articles"`
	FromAPI  bool              `json:"from_api"`
	Summary  string            `json:"summary,omitempty"`
	Sources  []string          `json:"sources"`
	Error    string            `json:"error,omitempty"`
}

func readNaturalInput(query, path string) ([]string, error) {
	if path != "" && query != "" {
		return nil, fmt.Errorf("use either -query or -queries")
	}
	queries := []string{query}
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &queries); err != nil {
			return nil, fmt.Errorf("queries must contain one JSON array of strings: %w", err)
		}
	}
	if len(queries) == 0 || len(queries) > 100 {
		return nil, fmt.Errorf("provide between 1 and 100 requests")
	}
	for i, query := range queries {
		queries[i] = strings.TrimSpace(query)
		if queries[i] == "" || len(queries[i]) > 8000 {
			return nil, fmt.Errorf("request %d must contain 1 to 8000 bytes of text", i+1)
		}
	}
	return queries, nil
}

func runNaturalCLI(fs *flag.FlagSet, query, path, cache, output string, defaults newsapi.Request, pretty bool) error {
	var conflicts []string
	var inputFlags int
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "query", "queries":
			inputFlags++
		case "q", "topic", "country", "days", "articles", "batch":
			conflicts = append(conflicts, "-"+f.Name)
		}
	})
	if inputFlags != 1 || len(conflicts) > 0 || fs.NArg() > 0 {
		return fmt.Errorf("use one of -query or -queries without structured search flags")
	}
	queries, err := readNaturalInput(query, path)
	if err != nil {
		return err
	}
	client, err := newModelClient()
	if err != nil {
		return err
	}
	var failures []error
	for result := range processNatural(context.Background(), queries, client, defaults, cache) {
		if result.Error != "" {
			failures = append(failures, fmt.Errorf("%s: %s", result.ID, result.Error))
		}
		if output != "" {
			dir := filepath.Join(output, result.ID)
			if err := newsapi.SaveArticles(dir, result.Articles); err != nil {
				failures = append(failures, err)
			}
		}
		if err := writeNaturalResult(os.Stdout, result, pretty); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func writeNaturalResult(w io.Writer, result naturalResult, pretty bool) error {
	if !pretty {
		return json.NewEncoder(w).Encode(result)
	}
	var text strings.Builder
	fmt.Fprintf(&text, "\n%s\n%s\n", result.Query, strings.Repeat("=", 60))
	if result.Error != "" {
		fmt.Fprintf(&text, "\nRequest needs attention: %s\n", result.Error)
	}
	if result.Summary != "" {
		fmt.Fprintf(&text, "\nSummary\n-------\n%s\n", result.Summary)
	}
	if result.Search.Topic != "" {
		fmt.Fprintf(&text, "\nArticles: %s | Past %d day(s)\n", result.Search.Topic, result.Search.Days)
		printArticles(&text, result.Articles, result.Search.Articles, result.FromAPI)
	}
	fmt.Fprintln(&text)
	_, err := io.WriteString(w, text.String())
	return err
}

func processNatural(ctx context.Context, queries []string, client *modelClient, defaults newsapi.Request, cache string) <-chan naturalResult {
	jobs := make(chan int)
	results := make(chan naturalResult)
	go func() {
		defer close(jobs)
		for i := range queries {
			jobs <- i
		}
	}()
	var workers sync.WaitGroup
	for range 2 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range jobs {
				result := naturalResult{ID: fmt.Sprintf("request_%03d", i+1), Query: queries[i]}
				search, err := client.extract(ctx, queries[i])
				result.Search = search
				if err == nil {
					req := defaults
					req.Topic, req.Days, req.Limit = search.Topic, search.Days, search.Articles
					result.Articles, result.FromAPI, err = fetchArticles(cache, req)
				}
				if err == nil && len(result.Articles) > 0 {
					result.Summary, result.Sources, err = client.summarize(ctx, queries[i], result.Articles)
				}
				if err != nil {
					result.Error = err.Error()
				}
				results <- result
			}
		}()
	}
	go func() {
		workers.Wait()
		close(results)
	}()
	return results
}
