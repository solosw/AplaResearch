package state

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	"aplaresearch/internal/vstheme"
)

const themePrefix = "theme:"

// ThemePacks lists the desktop's imported themes. Ignore a damaged row without
// hiding other packages or letting its contents impersonate another package.
func ThemePacks(ctx context.Context, configDir string) ([]vstheme.Pack, error) {
	db, err := open(ctx, configDir)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "SELECT key, value FROM host_state WHERE key GLOB ? ORDER BY key", themePrefix+"*")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	packs := make([]vstheme.Pack, 0)
	for rows.Next() {
		var key string
		var data []byte
		if err := rows.Scan(&key, &data); err != nil {
			return nil, err
		}
		var pack vstheme.Pack
		if !utf8.Valid(data) || json.Unmarshal(data, &pack) != nil || key != themePrefix+pack.ID || vstheme.Validate(pack) != nil {
			continue
		}
		packs = append(packs, pack)
	}
	return packs, rows.Err()
}

// PutTheme atomically replaces one package with just its parsed theme data.
func PutTheme(ctx context.Context, configDir string, pack vstheme.Pack) error {
	if err := vstheme.Validate(pack); err != nil {
		return err
	}
	data, err := json.Marshal(pack)
	if err != nil {
		return err
	}
	db, err := open(ctx, configDir)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, `INSERT INTO host_state(key,value) VALUES(?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value`, themePrefix+pack.ID, data)
	return err
}

// RemoveTheme leaves preferences, plugin state and other theme packages intact.
func RemoveTheme(ctx context.Context, configDir, id string) error {
	db, err := open(ctx, configDir)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, "DELETE FROM host_state WHERE key = ?", themePrefix+id)
	return err
}
