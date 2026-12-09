package rsreu

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

type CatalogOption struct {
	Value int    `json:"value"`
	Label string `json:"label"`
}

// DefaultFaculties — fallback, если сайт недоступен; актуальный список
// приходит в select[name=faculty] на любой странице каталога.
var DefaultFaculties = []CatalogOption{
	{1, "ФРТ"}, {2, "ФЭ"}, {3, "ФАИТУ"}, {4, "ФВТ"}, {5, "ИЭФ"}, {10, "ОА"}, {11, "ИДО"},
}

// ParseCatalog достаёт факультеты из select и группы из HTML-escaped JSON
// в атрибуте :options компонента SelectAutocomplete.
func ParseCatalog(htmlStr string) (faculties, groups []CatalogOption, err error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return nil, nil, err
	}
	doc.Find(`select[name="faculty"] option`).Each(func(_ int, o *goquery.Selection) {
		v, ok := o.Attr("value")
		label := strings.TrimSpace(o.Text())
		if !ok || v == "0" || label == "" {
			return
		}
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err != nil {
			return
		}
		faculties = append(faculties, CatalogOption{Value: n, Label: label})
	})
	raw, ok := doc.Find(`[data-component="SelectAutocomplete"]`).Attr(":options")
	if !ok {
		return faculties, nil, fmt.Errorf("%w: список групп не найден", ErrUnavailable)
	}
	var opts []struct {
		Value int    `json:"value"`
		Label string `json:"label"`
	}
	if err := json.Unmarshal([]byte(html.UnescapeString(raw)), &opts); err != nil {
		return faculties, nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	for _, o := range opts {
		if o.Value != 0 && strings.TrimSpace(o.Label) != "" {
			groups = append(groups, CatalogOption{Value: o.Value, Label: strings.TrimSpace(o.Label)})
		}
	}
	return faculties, groups, nil
}

func (c *Client) FetchCatalog(ctx context.Context, faculty string) (faculties, groups []CatalogOption, err error) {
	u := c.BaseURL + "?faculty=" + faculty
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", c.UA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	resp, err := c.httpc.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	resp.Body.Close()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 429 {
			return nil, nil, fmt.Errorf("%w: %w: HTTP %d", ErrUnavailable, ErrClientError, resp.StatusCode)
		}
		return nil, nil, fmt.Errorf("%w: HTTP %d", ErrUnavailable, resp.StatusCode)
	}
	return ParseCatalog(string(b))
}

// CatalogCache — запись kv-кэша каталога.
type CatalogCache struct {
	FetchedAt time.Time       `json:"fetched_at"`
	Faculties []CatalogOption `json:"faculties"`
	Groups    []CatalogOption `json:"groups"`
}
