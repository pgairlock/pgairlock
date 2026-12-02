// Command doclinks checks the links in README.md, docs/**/*.md and the docs
// site's pages (issue #263).
//
// Internal links are checked strictly: relative paths, links to this
// repository's files on GitHub (blob/main, tree/main), site pages
// (/pgairlock/<slug>/) and their #anchors must resolve. External links are
// checked only with -external, which the weekly maintenance workflow runs; a
// pull request never depends on a third-party site being up.
//
//	go run ./cmd/doclinks            # internal links
//	go run ./cmd/doclinks -external  # internal and external links
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

func main() {
	root := flag.String("root", ".", "repository root")
	external := flag.Bool("external", false, "also request every external link")
	flag.Parse()
	files, err := Docs(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "doclinks:", err)
		os.Exit(1)
	}
	broken, ext, err := CheckAll(*root, files)
	if err != nil {
		fmt.Fprintln(os.Stderr, "doclinks:", err)
		os.Exit(1)
	}
	if *external {
		broken = append(broken, checkExternal(ext)...)
	}
	for _, b := range broken {
		fmt.Fprintln(os.Stderr, b)
	}
	if len(broken) > 0 {
		fmt.Fprintf(os.Stderr, "doclinks: %d broken link(s)\n", len(broken))
		os.Exit(1)
	}
	fmt.Printf("doclinks: %d files, internal links ok; %d external links %s\n", len(files), len(ext),
		map[bool]string{true: "ok", false: "not checked (-external)"}[*external])
}

// checkExternal requests every distinct external URL once. 404, 410, 5xx and
// network errors are broken; 401, 403 and 429 (sites that refuse automated
// clients) are reported as warnings only.
func checkExternal(links []Link) []string {
	byURL := map[string][]Link{}
	for _, l := range links {
		u, _, _ := strings.Cut(l.Target, "#")
		byURL[u] = append(byURL[u], l)
	}
	urls := make([]string, 0, len(byURL))
	for u := range byURL {
		urls = append(urls, u)
	}
	slices.Sort(urls)
	client := &http.Client{Timeout: 30 * time.Second}
	var mu sync.Mutex
	var broken []string
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, u := range urls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			status, err := fetch(client, u)
			var problem string
			switch {
			case err != nil:
				problem = err.Error()
			case status == 401 || status == 403 || status == 429:
				fmt.Fprintf(os.Stderr, "doclinks: warning: %s answered %d (not counted as broken)\n", u, status)
			case status >= 400:
				problem = fmt.Sprintf("HTTP %d", status)
			}
			if problem != "" {
				mu.Lock()
				for _, l := range byURL[u] {
					broken = append(broken, l.String()+": "+problem)
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	slices.Sort(broken)
	return broken
}

func fetch(client *http.Client, u string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		req, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("User-Agent", "pgairlock-doclinks")
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		resp.Body.Close()
		// Some servers do not implement HEAD; retry those with GET.
		if method == http.MethodHead && (resp.StatusCode == 405 || resp.StatusCode == 404 || resp.StatusCode == 403) {
			continue
		}
		return resp.StatusCode, nil
	}
	return 0, fmt.Errorf("no response")
}
