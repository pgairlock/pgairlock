package llm

import (
	"embed"
	"fmt"
	"regexp"
)

// Prompts are English Markdown files reviewed like code (CODEOWNERS); they are
// the only trusted instructions a model receives.
//
//go:embed prompts/*.md
var prompts embed.FS

var promptName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// Prompt returns the system prompt for a task, e.g. "adversary".
func Prompt(task string) (string, error) {
	if !promptName.MatchString(task) {
		return "", fmt.Errorf("llm: invalid prompt name %q", task)
	}
	b, err := prompts.ReadFile("prompts/" + task + ".md")
	if err != nil {
		return "", fmt.Errorf("llm: no prompt for %q", task)
	}
	return string(b), nil
}
