package main

import (
	"embed"
	"fmt"
	"sort"
	"strings"

	"bloodthorn-presence/internal/config"
)

//go:embed templates/*.json
var templateFS embed.FS

const defaultTemplate = "full"

func templateNames() []string {
	entries, err := templateFS.ReadDir("templates")
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		names = append(names, strings.TrimSuffix(e.Name(), ".json"))
	}
	sort.Strings(names)
	return names
}

// renderTemplate returns the named config template with the placeholder
// client_id replaced by clientID.
func renderTemplate(name, clientID string) ([]byte, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		name = defaultTemplate
	}
	if err := validateProfileName(name); err != nil {
		return nil, fmt.Errorf("недопустимое имя шаблона %q", name)
	}
	data, err := templateFS.ReadFile("templates/" + name + ".json")
	if err != nil {
		return nil, fmt.Errorf("шаблон %q не найден. Доступные шаблоны: %s", name, strings.Join(templateNames(), ", "))
	}
	out := strings.Replace(string(data), config.PlaceholderClientID, clientID, 1)
	return []byte(out), nil
}

func describeTemplates() string {
	descriptions := map[string]string{
		"minimal":  "только тексты (details и state)",
		"full":     "полный пример: тексты, ссылки, картинки, пати, кнопки, таймеры",
		"buttons":  "тексты и кнопки, включён shuffle_bag",
		"images":   "картинки по внешним https-ссылкам, пати и таймеры",
		"streamer": "несколько типов активности, ссылки, пати, кнопки, shuffle_bag",
	}
	var b strings.Builder
	for _, name := range templateNames() {
		desc := descriptions[name]
		if desc == "" {
			desc = "шаблон конфигурации"
		}
		fmt.Fprintf(&b, "  %-9s — %s\n", name, desc)
	}
	return strings.TrimRight(b.String(), "\n")
}
