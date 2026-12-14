package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/local/rsreu-schedule/internal/rsreu"
	"github.com/local/rsreu-schedule/internal/store"
)

// Cache — kv-кэш каталога факультетов/групп (TTL 24ч, stale-fallback),
// общий для веб-панели, регистрации и зеркала.
type Cache struct {
	st        *store.Store
	sourceURL string
	ua        string
	mu        sync.Mutex
}

func New(st *store.Store, sourceURL, ua string) *Cache {
	return &Cache{st: st, sourceURL: sourceURL, ua: ua}
}

func (c *Cache) Get(ctx context.Context, faculty string) (rsreu.CatalogCache, bool, error) {
	key := "catalog:" + faculty
	fresh := func() (rsreu.CatalogCache, bool) {
		if raw, ok := c.st.KVGet(key); ok {
			var cc rsreu.CatalogCache
			if json.Unmarshal([]byte(raw), &cc) == nil && len(cc.Groups) > 0 && time.Since(cc.FetchedAt) < 24*time.Hour {
				return cc, true
			}
		}
		return rsreu.CatalogCache{}, false
	}
	if cc, ok := fresh(); ok {
		return cc, false, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if cc, ok := fresh(); ok {
		return cc, false, nil
	}
	client := rsreu.New(c.sourceURL, c.ua, 25*time.Second, 1)
	faculties, groups, err := client.FetchCatalog(ctx, faculty)
	if err == nil && len(groups) == 0 {
		err = fmt.Errorf("%w: пустой список групп факультета %s", rsreu.ErrUnavailable, faculty)
	}
	if err != nil {
		if raw, ok := c.st.KVGet(key); ok {
			var cc rsreu.CatalogCache
			if json.Unmarshal([]byte(raw), &cc) == nil && len(cc.Groups) > 0 {
				return cc, true, nil
			}
		}
		return rsreu.CatalogCache{}, false, err
	}
	cc := rsreu.CatalogCache{FetchedAt: time.Now(), Faculties: faculties, Groups: groups}
	if b, err := json.Marshal(cc); err == nil {
		c.st.KVSet(key, string(b))
	}
	if len(faculties) > 0 {
		if b, err := json.Marshal(faculties); err == nil {
			c.st.KVSet("catalog:faculties", string(b))
		}
	}
	return cc, false, nil
}

func (c *Cache) Faculties() []rsreu.CatalogOption {
	if raw, ok := c.st.KVGet("catalog:faculties"); ok {
		var f []rsreu.CatalogOption
		if json.Unmarshal([]byte(raw), &f) == nil && len(f) > 0 {
			return f
		}
	}
	return rsreu.DefaultFaculties
}

func (c *Cache) Label(faculty, group string) string {
	raw, ok := c.st.KVGet("catalog:" + faculty)
	if !ok {
		return ""
	}
	var cc rsreu.CatalogCache
	if json.Unmarshal([]byte(raw), &cc) != nil {
		return ""
	}
	for _, g := range cc.Groups {
		if strconv.Itoa(g.Value) == group {
			return g.Label
		}
	}
	return ""
}

// RefreshAll прогревает кэш всех факультетов и возвращает их id.
func (c *Cache) RefreshAll(ctx context.Context) ([]string, error) {
	ids := []string{}
	var lastErr error
	for _, f := range c.Faculties() {
		id := strconv.Itoa(f.Value)
		if _, _, err := c.Get(ctx, id); err != nil {
			lastErr = err
			continue
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, lastErr
	}
	return ids, nil
}
