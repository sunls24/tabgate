package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	tabgate "tabgate/sdk"
)

const (
	targetURL     = "https://www.google.com/"
	searchInput   = `textarea[name="q"]`
	searchButton  = `.FPdoLc input[name="btnK"]`
	searchResults = `body:has(#botstuff) #rso .MjjYud:has(h3)`
	defaultQuery  = "TabGate"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	gatewayURL := flag.String("gateway", "http://127.0.0.1:8787", "Gateway HTTP URL")
	tagList := flag.String("tags", "", "comma-separated required Agent tags")
	query := flag.String("query", defaultQuery, "Google search query")
	flag.Parse()
	*query = strings.TrimSpace(*query)
	if *query == "" {
		return fmt.Errorf("query must not be empty")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	client, err := tabgate.NewClient(*gatewayURL)
	if err != nil {
		return err
	}
	agent, err := client.Acquire(ctx, splitTags(*tagList)...)
	if err != nil {
		return fmt.Errorf("acquire agent: %w", err)
	}
	defer func() {
		closeCtx, cancelClose := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelClose()
		_ = agent.Close(closeCtx)
	}()

	tab, err := agent.Browser().NewTab(ctx, tabgate.WithTabActive(true))
	if err != nil {
		return fmt.Errorf("create tab: %w", err)
	}
	defer func() {
		closeCtx, cancelClose := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelClose()
		_ = tab.Close(closeCtx)
	}()

	result, err := tab.Run(
		ctx,
		tabgate.Navigate(targetURL).WithID("navigate"),
		tabgate.Fill(searchInput, *query).WithID("query"),
		tabgate.Click(searchButton).WithID("search"),
		tabgate.ExtractAll(
			searchResults,
			tabgate.TextField("title", "h3"),
			tabgate.AttrField("url", "a:has(h3)", "href"),
			tabgate.TextField("summary", ".VwiC3b"),
		).WithID("results"),
	)
	if err != nil {
		return fmt.Errorf("execute actions: %w", err)
	}
	if len(result) != 2 {
		return fmt.Errorf("unexpected result count: %d", len(result))
	}
	results, err := resultExtract(result, "results")
	if err != nil {
		return err
	}
	if len(results) == 0 {
		return fmt.Errorf("Google returned an empty result list")
	}

	fmt.Printf("query: %s\n\nresults:\n", *query)
	for index, item := range results {
		fmt.Printf("\n%d. %s\n", index+1, strings.TrimSpace(item["title"]))
		if url := strings.TrimSpace(item["url"]); url != "" {
			fmt.Println(url)
		}
		if summary := strings.TrimSpace(item["summary"]); summary != "" {
			fmt.Println(summary)
		}
	}
	return nil
}

func resultExtract(results []tabgate.ActionResult, id string) ([]tabgate.ExtractedItem, error) {
	for _, result := range results {
		if result.ID == id && result.Extract != nil {
			return result.Extract, nil
		}
	}
	return nil, fmt.Errorf("action %q returned no extract result", id)
}

func splitTags(value string) []string {
	return strings.FieldsFunc(value, func(r rune) bool {
		return r == ','
	})
}
