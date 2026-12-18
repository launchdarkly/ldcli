package output

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type Repo struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`

	abs string
}

func NewRepos(dirs []string) []Repo {
	repos := make([]Repo, 0, len(dirs))
	count := map[string]int{}
	for _, d := range dirs {
		abs, err := filepath.Abs(d)
		if err != nil {
			abs = d
		}
		r := Repo{Name: repoName(abs), Dir: d, abs: abs}
		count[r.Name]++
		repos = append(repos, r)
	}
	for i := range repos {
		if count[repos[i].Name] > 1 {
			repos[i].Name += "@" + filepath.Base(repos[i].abs)
		}
	}
	used := map[string]int{}
	for i := range repos {
		used[repos[i].Name]++
		if n := used[repos[i].Name]; n > 1 {
			repos[i].Name += "#" + strconv.Itoa(n)
		}
	}
	return repos
}

func repoName(abs string) string {
	out, err := exec.Command("git", "-C", abs, "remote", "get-url", "origin").Output()
	if url := strings.TrimSpace(string(out)); err == nil && url != "" {
		url = strings.TrimSuffix(strings.TrimSuffix(url, "/"), ".git")
		if i := strings.LastIndexAny(url, "/:"); i >= 0 {
			url = url[i+1:]
		}
		if url != "" {
			return url
		}
	}
	return filepath.Base(abs)
}

func (o Options) place(path string) (repo, file string) {
	if len(o.Repos) < 2 {
		return "", rel(path, o.PathBase)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", path
	}
	best := -1
	for i, r := range o.Repos {
		if abs == r.abs || strings.HasPrefix(abs, r.abs+string(filepath.Separator)) {
			if best < 0 || len(r.abs) > len(o.Repos[best].abs) {
				best = i
			}
		}
	}
	if best < 0 {
		return "", rel(path, o.PathBase)
	}
	return o.Repos[best].Name, rel(abs, o.Repos[best].abs)
}
