package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/AlecAivazis/survey/v2"
	"github.com/Masterminds/semver/v3"
	"gopkg.in/yaml.v3"
)

func main() {
	fmt.Println("dcup: Docker Compose Image Updater")

	composePath := "docker-compose.yml"
	data, err := os.ReadFile(composePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading %s: %v\n", composePath, err)
		os.Exit(1)
	}

	var compose map[string]interface{}
	err = yaml.Unmarshal(data, &compose)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error parsing YAML: %v\n", err)
		os.Exit(1)
	}

	services, ok := compose["services"].(map[string]interface{})
	if !ok {
		fmt.Fprintln(os.Stderr, "No services found in docker-compose.yml")
		os.Exit(1)
	}

	updates := map[string]string{}

	for name, svc := range services {
		service, ok := svc.(map[string]interface{})
		if !ok {
			continue
		}
		img, ok := service["image"].(string)
		if !ok {
			continue
		}
		registry, repo, curTag := parseImage(img)
		tags, err := fetchTags(registry, repo)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error fetching tags for %s: %v\n", repo, err)
			continue
		}
		candidates := filterTags(curTag, tags)
		if len(candidates) == 0 {
			fmt.Printf("%s: no newer tags found for %s\n", name, img)
			continue
		}
		choice := ""
		prompt := &survey.Select{
			Message: fmt.Sprintf("Update %s (%s)?", name, img),
			Options: append([]string{"(keep current)"}, candidates...),
		}
		survey.AskOne(prompt, &choice)
		if choice != "" && choice != "(keep current)" {
			updates[name] = fmt.Sprintf("%s:%s", repo, choice)
		}
	}

	if len(updates) == 0 {
		fmt.Println("No updates selected.")
		return
	}

	for name, newImg := range updates {
		service := services[name].(map[string]interface{})
		service["image"] = newImg
	}

	out, err := yaml.Marshal(compose)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error marshaling YAML: %v\n", err)
		os.Exit(1)
	}
	err = os.WriteFile(composePath, out, 0644)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error writing %s: %v\n", composePath, err)
		os.Exit(1)
	}
	fmt.Println("docker-compose.yml updated.")
}

// parseImage splits image into registry, repo, tag
func parseImage(img string) (registry, repo, tag string) {
	// [registry/][repo][:tag]
	parts := strings.SplitN(img, "/", 3)
	if len(parts) == 3 && strings.Contains(parts[0], ".") {
		// registry specified
		reg := parts[0]
		repo := parts[1] + "/" + strings.Split(parts[2], ":")[0]
		tag := "latest"
		if i := strings.Index(parts[2], ":"); i >= 0 {
			tag = parts[2][i+1:]
		}
		return reg, repo, tag
	} else if len(parts) == 2 && strings.Contains(parts[0], ".") {
		// registry specified, no org
		reg := parts[0]
		repo := strings.Split(parts[1], ":")[0]
		tag := "latest"
		if i := strings.Index(parts[1], ":"); i >= 0 {
			tag = parts[1][i+1:]
		}
		return reg, repo, tag
	}
	// default: docker.io
	repoTag := parts[len(parts)-1]
	repo = strings.Split(repoTag, ":")[0]
	tag = "latest"
	if i := strings.Index(repoTag, ":"); i >= 0 {
		tag = repoTag[i+1:]
	}
	if len(parts) == 2 {
		repo = parts[0] + "/" + repo
	}
	return "docker.io", repo, tag
}

// fetchTags queries the appropriate registry for tags, using ~/.docker/config.json for auth
func fetchTags(registry, repo string) ([]string, error) {
	cfg, _ := loadDockerConfig()
	client := &http.Client{}
	var url string
	var req *http.Request
	var err error
	if registry == "docker.io" {
		if !strings.Contains(repo, "/") {
			repo = "library/" + repo
		}
		url = fmt.Sprintf("https://registry.hub.docker.com/v2/repositories/%s/tags?page_size=100", repo)
		req, err = http.NewRequest("GET", url, nil)
	} else {
		url = fmt.Sprintf("https://%s/v2/%s/tags/list", registry, repo)
		req, err = http.NewRequest("GET", url, nil)
	}
	if err != nil {
		return nil, err
	}
	if cfg != nil {
		auth := cfg.AuthFor(registry)
		if auth != "" {
			req.Header.Set("Authorization", "Basic "+auth)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if registry == "docker.io" {
		var result struct {
			Results []struct{ Name string `json:"name"` }
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			return nil, err
		}
		tags := make([]string, 0, len(result.Results))
		for _, r := range result.Results {
			tags = append(tags, r.Name)
		}
		return tags, nil
	} else {
		var result struct {
			Tags []string `json:"tags"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			return nil, err
		}
		return result.Tags, nil
	}
}

type dockerConfig struct {
	Auths map[string]struct {
		Auth string `json:"auth"`
	} `json:"auths"`
}

func loadDockerConfig() (*dockerConfig, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(home, ".docker", "config.json")
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var cfg dockerConfig
	if err := json.NewDecoder(f).Decode(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *dockerConfig) AuthFor(registry string) string {
	if c == nil {
		return ""
	}
	if a, ok := c.Auths[registry]; ok {
		return a.Auth
	}
	// try with https:// prefix
	if a, ok := c.Auths["https://"+registry]; ok {
		return a.Auth
	}
	return ""
}

// filterTags returns newer tags matching the format
func filterTags(cur string, tags []string) []string {
	var out []string
	curBase, curSuffix := splitSuffix(cur)
	curVer, err := semver.NewVersion(curBase)
	for _, t := range tags {
		base, suffix := splitSuffix(t)
		if suffix != curSuffix {
			continue
		}
		ver, err2 := semver.NewVersion(base)
		if err == nil && err2 == nil && ver.GreaterThan(curVer) {
			out = append(out, t)
		} else if err != nil && err2 != nil && t > cur {
			// fallback: lexicographic for non-semver
			out = append(out, t)
		}
	}
	return out
}

// splitSuffix splits version and suffix (e.g. 1.2.3-slim)
func splitSuffix(tag string) (string, string) {
	if i := strings.Index(tag, "-"); i >= 0 {
		return tag[:i], tag[i:]
	}
	return tag, ""
}
