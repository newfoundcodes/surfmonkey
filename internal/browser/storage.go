package browser

import (
	"context"
	"encoding/json"
)

// StorageArea identifies localStorage or sessionStorage.
func normaliseStorageArea(area string) (string, error) {
	switch area {
	case "", "local", "localStorage":
		return "local", nil
	case "session", "sessionStorage":
		return "session", nil
	}
	return "", NewError(CodeInvalidArgument, "storage area must be local or session")
}

// StorageList returns every key of the storage area.
func (p *Page) StorageList(ctx context.Context, area string) (map[string]string, error) {
	a, err := normaliseStorageArea(area)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	err = p.Do(ctx, 0, func(ctx context.Context) error {
		return p.callJSInto(ctx, jsStorage, map[string]any{"area": a, "op": "list"}, &out)
	})
	return out, err
}

// StorageGet returns one key.
func (p *Page) StorageGet(ctx context.Context, area, key string) (*string, error) {
	a, err := normaliseStorageArea(area)
	if err != nil {
		return nil, err
	}
	var out *string
	err = p.Do(ctx, 0, func(ctx context.Context) error {
		raw, err := p.callJS(ctx, jsStorage, map[string]any{"area": a, "op": "get", "key": key})
		if err != nil {
			return err
		}
		if string(raw) == "null" {
			return nil
		}
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return WrapError(CodeInternal, err, "decode storage value")
		}
		out = &s
		return nil
	})
	return out, err
}

// StorageSet stores keys.
func (p *Page) StorageSet(ctx context.Context, area string, items map[string]string) (int, error) {
	a, err := normaliseStorageArea(area)
	if err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, NewError(CodeInvalidArgument, "items are required")
	}
	var n int
	err = p.Do(ctx, 0, func(ctx context.Context) error {
		return p.callJSInto(ctx, jsStorage, map[string]any{"area": a, "op": "setMany", "items": items}, &n)
	})
	return n, err
}

// StorageRemove deletes one key.
func (p *Page) StorageRemove(ctx context.Context, area, key string) error {
	a, err := normaliseStorageArea(area)
	if err != nil {
		return err
	}
	return p.Do(ctx, 0, func(ctx context.Context) error {
		_, err := p.callJS(ctx, jsStorage, map[string]any{"area": a, "op": "remove", "key": key})
		return err
	})
}

// StorageClear deletes every key.
func (p *Page) StorageClear(ctx context.Context, area string) (int, error) {
	a, err := normaliseStorageArea(area)
	if err != nil {
		return 0, err
	}
	var n int
	err = p.Do(ctx, 0, func(ctx context.Context) error {
		return p.callJSInto(ctx, jsStorage, map[string]any{"area": a, "op": "clear"}, &n)
	})
	return n, err
}
