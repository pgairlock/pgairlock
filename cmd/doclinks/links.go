package main

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const (
	// siteBase is the path every docs site page is served under.
	siteBase = "/pgairlock/"
	// siteURL is the published docs site.
	siteURL = "https://pgairlock.github.io/pgairlock/"
	// repoURL prefixes links to this repository's default branch.
	repoURL = "https://github.com/pgairlock/pgairlock/"
	// siteContent and sitePublic are the site's pages and static files.
	siteContent = "docs/site/src/content/docs"
	sitePublic  = "docs/site/public"
)

// Link is one link found in a document.
type Link struct {
	File   string // slash-separated, relative to the root
	Line   int
	Target string
}

func (l Link) String() string { return fmt.Sprintf("%s:%d: %s", l.File, l.Line, l.Target) }

// Docs returns the documents the checker reads, relative to root and sorted:
// README.md, every Markdown file under docs/ and every page of the site.
func Docs(root string) ([]string, error) {
	out := []string{"README.md"}
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "dist" || d.Name() == ".astro") {
			return filepath.SkipDir
		}
		if !d.IsDir() && (strings.HasSuffix(p, ".md") || strings.HasSuffix(p, ".mdx")) {
			rel, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(out)
	return out, err
}

var (
	fenceLine  = regexp.MustCompile("^\\s*(```+|~~~+)")
	mdLink     = regexp.MustCompile(`!?\[(?:[^\[\]]|\[[^\[\]]*\])*\]\(\s*<?([^()\s>]+(?:\([^()\s]*\))?[^()\s>]*)>?(?:\s+"[^"]*")?\s*\)`)
	imageLink  = regexp.MustCompile(`!\[[^\]]*\]\(\s*<?([^()\s>]+)>?(?:\s+"[^"]*")?\s*\)`)
	refDef     = regexp.MustCompile(`^\s{0,3}\[[^\]]+\]:\s*<?(\S+?)>?(?:\s+"[^"]*")?\s*$`)
	autoLink   = regexp.MustCompile(`<(https?://[^>\s]+)>`)
	hrefAttr   = regexp.MustCompile(`\b(?:href|src)=["']([^"'{}]+)["']`)
	headingMD  = regexp.MustCompile(`^\s{0,3}(#{1,6})\s+(.+?)\s*#*\s*$`)
	idAttr     = regexp.MustCompile(`\b(?:id|name)=["']([^"']+)["']`)
	mdLinkText = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	htmlTag    = regexp.MustCompile(`<[^>]+>`)
)

// Extract returns the links in a Markdown or MDX document, skipping fenced
// code blocks and code spans. HTML comments are skipped too.
func Extract(file, text string) []Link {
	var out []Link
	inFence, fence := false, ""
	inComment := false
	for i, line := range strings.Split(text, "\n") {
		if m := fenceLine.FindStringSubmatch(line); m != nil {
			switch {
			case !inFence:
				inFence, fence = true, m[1]
			case strings.HasPrefix(strings.TrimSpace(line), fence[:1]) && len(strings.TrimSpace(line)) >= len(fence) && strings.Trim(strings.TrimSpace(line), fence[:1]) == "":
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		line = stripCodeSpans(line)
		// Drop HTML comments, including ones spanning lines.
		for {
			if inComment {
				j := strings.Index(line, "-->")
				if j < 0 {
					line = ""
					break
				}
				line, inComment = line[j+3:], false
				continue
			}
			j := strings.Index(line, "<!--")
			if j < 0 {
				break
			}
			rest := line[j+4:]
			k := strings.Index(rest, "-->")
			if k < 0 {
				line, inComment = line[:j], true
				break
			}
			line = line[:j] + rest[k+3:]
		}
		add := func(t string) { out = append(out, Link{File: file, Line: i + 1, Target: t}) }
		found := map[string]bool{}
		for _, re := range []*regexp.Regexp{mdLink, imageLink} {
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				if !found[m[0]+m[1]] {
					found[m[0]+m[1]] = true
					add(m[1])
				}
			}
		}
		if m := refDef.FindStringSubmatch(line); m != nil {
			add(m[1])
		}
		for _, m := range autoLink.FindAllStringSubmatch(line, -1) {
			add(m[1])
		}
		for _, m := range hrefAttr.FindAllStringSubmatch(line, -1) {
			add(m[1])
		}
	}
	return out
}

// Anchors returns the heading anchors of a Markdown document as GitHub and
// Starlight (github-slugger) compute them, plus explicit id and name
// attributes.
func Anchors(text string) map[string]bool {
	out := map[string]bool{"": true, "_top": true}
	seen := map[string]int{}
	inFence, fence := false, ""
	for _, line := range strings.Split(text, "\n") {
		if m := fenceLine.FindStringSubmatch(line); m != nil {
			if !inFence {
				inFence, fence = true, m[1]
			} else if strings.Trim(strings.TrimSpace(line), fence[:1]) == "" {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		for _, m := range idAttr.FindAllStringSubmatch(line, -1) {
			out[m[1]] = true
		}
		m := headingMD.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		s := Slug(m[2])
		if n := seen[s]; n > 0 {
			out[fmt.Sprintf("%s-%d", s, n)] = true
		} else {
			out[s] = true
		}
		seen[s]++
	}
	return out
}

// Slug is github-slugger's slug of a heading's text: Markdown links keep
// their text, code backticks, HTML tags and punctuation are dropped, letters
// are lower-cased and spaces become hyphens.
func Slug(heading string) string {
	h := mdLinkText.ReplaceAllString(heading, "$1")
	h = htmlTag.ReplaceAllString(h, "")
	var b strings.Builder
	for _, r := range strings.ToLower(h) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Checker resolves internal links against a repository root.
type Checker struct {
	Root    string
	anchors map[string]map[string]bool
}

// External reports whether a link leaves the repository and the docs site.
func External(target string) bool {
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	switch h := u.Hostname(); h {
	case "localhost", "127.0.0.1", "::1":
		return false // a local server the docs tell the reader to start
	}
	return !strings.HasPrefix(target, siteURL) && !repoFile(target)
}

// repoFile reports a link to a file or directory on the default branch.
func repoFile(target string) bool {
	return strings.HasPrefix(target, repoURL+"blob/main/") || strings.HasPrefix(target, repoURL+"tree/main/")
}

// Check returns an error for an internal link that does not resolve, and nil
// for a resolving internal link or an external one (see External).
func (c *Checker) Check(l Link) error {
	t := l.Target
	u, err := url.Parse(t)
	if err != nil {
		return fmt.Errorf("unparsable link: %v", err)
	}
	switch {
	case u.Scheme == "mailto", u.Hostname() == "localhost", u.Hostname() == "127.0.0.1", u.Hostname() == "::1":
		return nil
	case repoFile(t):
		p := strings.TrimPrefix(strings.TrimPrefix(u.Path, "/pgairlock/pgairlock/blob/main/"), "/pgairlock/pgairlock/tree/main/")
		return c.file(p, u.Fragment)
	case strings.HasPrefix(t, siteURL):
		return c.site(u.Path, u.Fragment)
	case u.Scheme != "" || u.Host != "":
		return nil // external
	}
	inSite := strings.HasPrefix(l.File, siteContent+"/")
	if inSite {
		// The site resolves links as URLs relative to the page's URL.
		page, err := url.Parse(pageURL(strings.TrimPrefix(l.File, siteContent+"/")))
		if err != nil {
			return err
		}
		r := page.ResolveReference(u)
		if u.Path == "" {
			return c.file(l.File, u.Fragment)
		}
		return c.site(r.Path, r.Fragment)
	}
	if strings.HasPrefix(u.Path, "/") {
		return fmt.Errorf("absolute path outside the site: use a path relative to %s", l.File)
	}
	if u.Path == "" {
		return c.file(l.File, u.Fragment)
	}
	p := path.Join(path.Dir(l.File), u.Path)
	if p == ".." || strings.HasPrefix(p, "../") {
		return fmt.Errorf("points outside the repository")
	}
	return c.file(p, u.Fragment)
}

// pageURL is the site URL of a content file (relative to the content dir).
func pageURL(rel string) string {
	slug := strings.TrimSuffix(strings.TrimSuffix(rel, ".mdx"), ".md")
	slug = strings.TrimSuffix(strings.TrimSuffix(slug, "/index"), "index")
	if slug == "" {
		return siteBase
	}
	return siteBase + slug + "/"
}

// site resolves a site path (/pgairlock/…) to a content page or a public file.
func (c *Checker) site(p, fragment string) error {
	rest, ok := strings.CutPrefix(p, siteBase)
	if !ok && p+"/" != siteBase {
		return fmt.Errorf("site link outside %s", siteBase)
	}
	if rest == "" || strings.HasSuffix(rest, "/") {
		slug := strings.TrimSuffix(rest, "/")
		cands := []string{siteContent + "/index.md", siteContent + "/index.mdx"}
		if slug != "" {
			cands = []string{siteContent + "/" + slug + ".md", siteContent + "/" + slug + ".mdx", siteContent + "/" + slug + "/index.md", siteContent + "/" + slug + "/index.mdx"}
		}
		for _, f := range cands {
			if _, err := os.Stat(filepath.Join(c.Root, filepath.FromSlash(f))); err == nil {
				return c.file(f, fragment)
			}
		}
		return fmt.Errorf("no site page %s (looked for %s)", p, strings.Join(cands, ", "))
	}
	// A file served from public/, or an extra file the build writes.
	if rest == "llms.txt" || rest == "llms-full.txt" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(c.Root, sitePublic, filepath.FromSlash(rest))); err == nil {
		return nil
	}
	return fmt.Errorf("no site page or public file %s (a page link ends with /)", p)
}

// file checks that p (relative to the root) exists and, for a Markdown file,
// that fragment is one of its anchors.
func (c *Checker) file(p, fragment string) error {
	full := filepath.Join(c.Root, filepath.FromSlash(p))
	st, err := os.Stat(full)
	if err != nil {
		return fmt.Errorf("no such file or directory %s", p)
	}
	if fragment == "" || st.IsDir() {
		return nil
	}
	if !strings.HasSuffix(p, ".md") && !strings.HasSuffix(p, ".mdx") {
		if regexp.MustCompile(`^L\d+(-L\d+)?$`).MatchString(fragment) {
			return nil // a line anchor on GitHub
		}
		return fmt.Errorf("anchor #%s on a file that is not Markdown", fragment)
	}
	if c.anchors == nil {
		c.anchors = map[string]map[string]bool{}
	}
	a, ok := c.anchors[p]
	if !ok {
		b, err := os.ReadFile(full)
		if err != nil {
			return err
		}
		a = Anchors(string(b))
		c.anchors[p] = a
	}
	if !a[fragment] {
		return fmt.Errorf("no heading #%s in %s", fragment, p)
	}
	return nil
}

// CheckAll reads every document and returns the broken internal links and
// the external links, both in file order.
func CheckAll(root string, files []string) (broken []string, external []Link, err error) {
	c := &Checker{Root: root}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			return nil, nil, err
		}
		for _, l := range Extract(f, string(b)) {
			if External(l.Target) {
				external = append(external, l)
				continue
			}
			if err := c.Check(l); err != nil {
				broken = append(broken, l.String()+": "+err.Error())
			}
		}
	}
	return broken, external, nil
}

// stripCodeSpans removes inline code spans (a run of n backticks up to the
// next run of exactly n) from a line.
func stripCodeSpans(line string) string {
	var b strings.Builder
	for i := 0; i < len(line); {
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		n := 0
		for i+n < len(line) && line[i+n] == '`' {
			n++
		}
		closeAt := -1
		for j := i + n; j < len(line); {
			if line[j] != '`' {
				j++
				continue
			}
			m := 0
			for j+m < len(line) && line[j+m] == '`' {
				m++
			}
			if m == n {
				closeAt = j + m
				break
			}
			j += m
		}
		if closeAt < 0 { // no closing run: literal backticks
			b.WriteString(line[i : i+n])
			i += n
			continue
		}
		i = closeAt
	}
	return b.String()
}
