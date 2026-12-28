package static

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/aryanmaurya1/kluster/internal/model"
)

// FileConfig represents the top-level structure of static.yaml.
type FileConfig struct {
	CustomApps []CustomAppConfig     `json:"customApps"`
	Bookmarks  []model.BookmarkGroup `json:"bookmarks"`
}

// CustomAppConfig defines a non-Kubernetes app entry in static.yaml.
type CustomAppConfig struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Group       string `json:"group"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
	Order       *int   `json:"order"`
}

// LoadFile reads and normalizes static.yaml from disk.
// A missing file is treated as empty configuration (no error).
func LoadFile(path string) ([]model.App, []model.BookmarkGroup, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("read static config %q: %w", path, err)
	}

	return Parse(data)
}

// Parse unmarshals raw YAML bytes into normalized static Apps and BookmarkGroups.
func Parse(data []byte) ([]model.App, []model.BookmarkGroup, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil, nil
	}

	var raw FileConfig
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, nil, fmt.Errorf("parse static config yaml: %w", err)
	}

	apps := make([]model.App, 0, len(raw.CustomApps))
	for i, item := range raw.CustomApps {
		name := strings.TrimSpace(item.Name)
		rawURL := strings.TrimSpace(item.URL)
		if name == "" || rawURL == "" {
			continue
		}

		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = fmt.Sprintf("static/%s-%d", slugify(name), i)
		}

		group := strings.TrimSpace(item.Group)
		if group == "" {
			group = "Infrastructure"
		}

		displayURL := deriveDisplayURL(rawURL)
		description := strings.TrimSpace(item.Description)
		if description == "" {
			description = displayURL
		}

		icon := strings.TrimSpace(item.Icon)
		if icon == "" {
			icon = slugify(name)
		}

		apps = append(apps, model.App{
			ID:              id,
			Name:            name,
			URL:             rawURL,
			DisplayURL:      displayURL,
			Group:           group,
			Icon:            icon,
			Description:     description,
			Order:           item.Order,
			Source:          model.SourceStatic,
			SourceDetail:    "External LAN",
			ResourceName:    "static.yaml",
			Status:          model.StatusUnknown,
			DiscoveryReason: "Loaded from static.yaml ConfigMap",
		})
	}

	bookmarks := make([]model.BookmarkGroup, 0, len(raw.Bookmarks))
	for _, bg := range raw.Bookmarks {
		groupName := strings.TrimSpace(bg.Group)
		if groupName == "" {
			groupName = "Bookmarks"
		}
		items := make([]model.BookmarkItem, 0, len(bg.Items))
		for _, item := range bg.Items {
			n := strings.TrimSpace(item.Name)
			u := strings.TrimSpace(item.URL)
			if n == "" || u == "" {
				continue
			}
			items = append(items, model.BookmarkItem{
				Name: n,
				URL:  u,
				Icon: strings.TrimSpace(item.Icon),
			})
		}
		if len(items) > 0 {
			bookmarks = append(bookmarks, model.BookmarkGroup{
				Group: groupName,
				Items: items,
			})
		}
	}

	return apps, bookmarks, nil
}

func deriveDisplayURL(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return strings.TrimSuffix(rawURL, "/")
	}
	return parsed.Host + strings.TrimSuffix(parsed.Path, "/")
}

func slugify(raw string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(raw) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "app"
	}
	return out
}
