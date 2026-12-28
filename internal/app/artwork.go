package app

import (
	"context"
	_ "image/jpeg"
	_ "image/png"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"bili23-mygo/internal/bilibili"
)

type cachedArt struct {
	bmp    *ui.Bitmap
	failed bool
	used   time.Time
	size   int
}

// artCache asynchronously downloads and decodes cover/avatar thumbnails with bounded memory.
type artCache struct {
	client *bilibili.Client
	post   func(func())
	items  map[string]*cachedArt
	busy   map[string]bool
	sem    chan struct{}
	size   int
	limit  int
}

func newArtCache(client *bilibili.Client, post func(func())) *artCache {
	return &artCache{
		client: client,
		post:   post,
		items:  map[string]*cachedArt{},
		busy:   map[string]bool{},
		sem:    make(chan struct{}, 6),
		limit:  32 << 20,
	}
}

func (c *artCache) get(rawURL string, maxSide int) *ui.Bitmap {
	if rawURL == "" || c == nil || c.client == nil {
		return nil
	}
	target := rawURL
	if maxSide > 0 && !strings.Contains(target, "@") && strings.Contains(target, "hdslb.com") {
		target = rawURL + "@" + itoa(maxSide) + "w.jpg"
	}
	now := time.Now()
	if item, ok := c.items[target]; ok {
		item.used = now
		return item.bmp
	}
	if c.busy[target] {
		return nil
	}
	c.busy[target] = true
	go func() {
		c.sem <- struct{}{}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		data, err := c.client.GetBytes(ctx, target)
		cancel()
		<-c.sem

		var bmp *ui.Bitmap
		if err == nil && len(data) > 0 {
			bmp, err = ui.DecodeBitmapScaled(data, max(160, maxSide))
		}
		c.post(func() {
			delete(c.busy, target)
			if err != nil || bmp == nil {
				c.add(target, &cachedArt{failed: true, used: time.Now()})
				return
			}
			c.add(target, &cachedArt{bmp: bmp, used: time.Now(), size: len(data)})
			time.AfterFunc(2*time.Second, func() { mygo.RunOnMain(bmp.ReleasePixels) })
		})
	}()
	return nil
}

func (c *artCache) add(key string, item *cachedArt) {
	c.items[key] = item
	c.size += item.size
	if c.size <= c.limit {
		return
	}
	keys := make([]string, 0, len(c.items))
	for k := range c.items {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int { return c.items[a].used.Compare(c.items[b].used) })
	for _, k := range keys {
		if c.size <= c.limit*3/4 {
			break
		}
		c.size -= c.items[k].size
		delete(c.items, k)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
