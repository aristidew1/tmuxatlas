package autoloop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The project map is written by Atlas, for free, so that agents do not spend tokens
// exploring the tree: folders with their file counts, the commands the project
// declares, its documentation and its latest commits. Agents read it at the start
// of a fresh session.

const (
	mapMaxDirs     = 70
	mapMaxScripts  = 40
	mapMaxCommits  = 8
	mapMaxDocFiles = 20
)

// buildProjectMap returns the map of the project as checked out in dir.
func buildProjectMap(dir, objective string) string {
	var sb strings.Builder
	head, _ := git(dir, "log", "-1", "--format=%h %s")
	fmt.Fprintf(&sb, "# Carte du projet (écrite par Atlas)\n\nCommit : %s\n", head)
	if objective != "" {
		fmt.Fprintf(&sb, "Objectif de la boucle : %s\n", strings.TrimSpace(objective))
	}

	files, _ := git(dir, "ls-files")
	list := strings.Split(files, "\n")
	if files == "" {
		list = nil
	}
	sb.WriteString("\n## Dossiers (nombre de fichiers suivis)\n")
	sb.WriteString(dirSummary(list))

	if cmds := projectCommands(dir, list); cmds != "" {
		sb.WriteString("\n## Commandes déclarées\n")
		sb.WriteString(cmds)
	}

	var docs []string
	for _, f := range list {
		base := strings.ToLower(filepath.Base(f))
		if base == "readme.md" || base == "claude.md" || base == "agents.md" || base == "contributing.md" ||
			(strings.HasPrefix(f, "docs/") && strings.HasSuffix(base, ".md")) {
			docs = append(docs, f)
		}
	}
	if len(docs) > 0 {
		sort.Slice(docs, func(i, j int) bool {
			return docRank(docs[i]) < docRank(docs[j]) || (docRank(docs[i]) == docRank(docs[j]) && docs[i] < docs[j])
		})
		if len(docs) > mapMaxDocFiles {
			docs = append(docs[:mapMaxDocFiles], fmt.Sprintf("… et %d autres", len(docs)-mapMaxDocFiles))
		}
		sb.WriteString("\n## Documentation (à lire si utile : conventions et règles du projet)\n")
		for _, d := range docs {
			fmt.Fprintf(&sb, "- %s\n", d)
		}
	}

	if log, err := git(dir, "log", fmt.Sprintf("-%d", mapMaxCommits), "--format=- %h %s"); err == nil && log != "" {
		sb.WriteString("\n## Derniers commits\n")
		sb.WriteString(log)
		sb.WriteString("\n")
	}
	return sb.String()
}

func docRank(path string) int {
	switch strings.ToLower(filepath.Base(path)) {
	case "claude.md", "agents.md":
		return 0
	case "readme.md":
		return 1
	}
	return 2
}

// dirSummary lists folders down to two levels, biggest first, bounded.
func dirSummary(files []string) string {
	counts := map[string]int{}
	for _, f := range files {
		parts := strings.Split(f, "/")
		if len(parts) == 1 {
			counts["."]++
			continue
		}
		counts[parts[0]+"/"]++
		if len(parts) > 2 {
			counts[parts[0]+"/"+parts[1]+"/"]++
		}
	}
	type entry struct {
		dir string
		n   int
	}
	var top []entry
	for d, n := range counts {
		top = append(top, entry{d, n})
	}
	sort.Slice(top, func(i, j int) bool { return top[i].dir < top[j].dir })
	if len(top) > mapMaxDirs {
		// Keep the first level and the biggest second-level folders.
		sort.Slice(top, func(i, j int) bool {
			li, lj := strings.Count(top[i].dir, "/"), strings.Count(top[j].dir, "/")
			if li != lj {
				return li < lj
			}
			return top[i].n > top[j].n
		})
		top = top[:mapMaxDirs]
		sort.Slice(top, func(i, j int) bool { return top[i].dir < top[j].dir })
	}
	var sb strings.Builder
	for _, e := range top {
		indent := ""
		if strings.Count(e.dir, "/") == 2 {
			indent = "  "
		}
		fmt.Fprintf(&sb, "%s- %s %d\n", indent, e.dir, e.n)
	}
	return sb.String()
}

var makeTarget = regexp.MustCompile(`(?m)^([A-Za-z0-9][A-Za-z0-9_.-]*):(?:[^=]|$)`)

// projectCommands lists scripts and targets the project declares.
func projectCommands(dir string, files []string) string {
	var lines []string
	add := func(s string) {
		if len(lines) < mapMaxScripts {
			lines = append(lines, s)
		}
	}
	// The package manager is the one whose lock file sits at the root: a pnpm or yarn
	// project named with npm commands sends agents to the wrong tool.
	runner := "npm run"
	for _, f := range files {
		switch f {
		case "pnpm-lock.yaml":
			runner = "pnpm run"
		case "yarn.lock":
			if runner == "npm run" {
				runner = "yarn run"
			}
		}
	}
	for _, f := range files {
		depth := strings.Count(f, "/")
		if depth > 2 {
			continue
		}
		base := filepath.Base(f)
		folder := filepath.Dir(f)
		prefix := ""
		if folder != "." {
			prefix = "(dans " + folder + ") "
		}
		switch base {
		case "package.json":
			data, err := os.ReadFile(filepath.Join(dir, f))
			if err != nil {
				continue
			}
			var pkg struct {
				Scripts map[string]string `json:"scripts"`
			}
			if json.Unmarshal(data, &pkg) != nil {
				continue
			}
			names := make([]string, 0, len(pkg.Scripts))
			for n := range pkg.Scripts {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				add(fmt.Sprintf("- %s%s %s → %s", prefix, runner, n, shortText(pkg.Scripts[n], 90)))
			}
		case "Makefile", "makefile":
			if depth > 0 {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, f))
			if err != nil {
				continue
			}
			var targets []string
			for _, m := range makeTarget.FindAllStringSubmatch(string(data), -1) {
				if m[1] != ".PHONY" && !strings.HasPrefix(m[1], ".") {
					targets = append(targets, m[1])
				}
			}
			if len(targets) > 0 {
				add("- make : " + strings.Join(uniq(targets), ", "))
			}
		case "go.mod":
			if depth == 0 {
				add("- Go : go build ./... · go test ./... · go vet ./...")
			}
		case "pyproject.toml", "setup.py":
			if depth == 0 {
				add("- Python : " + base)
			}
		case "Cargo.toml":
			if depth == 0 {
				add("- Rust : cargo build · cargo test")
			}
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func shortText(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
