package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"aplaresearch/internal/vstheme"
)

func themePack(id string) vstheme.Pack {
	return vstheme.Pack{ID: id, Name: "海蓝", Version: "2.0.0", Themes: []vstheme.Theme{
		{ID: "light", Label: "浅色", Kind: "vs", Colors: map[string]string{"editor.background": "#ffffff"}},
		{ID: "dark", Label: "深色", Kind: "vs-dark", Colors: map[string]string{"editor.background": "#141d26"}},
	}}
}

func TestThemePacks(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	check := func(want ...vstheme.Pack) {
		t.Helper()
		got, err := ThemePacks(ctx, dir)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("packs: %+v, want %+v, err %v", got, want, err)
		}
	}
	if err := Write(dir, "desktop", map[string]string{"Theme": "dark"}); err != nil {
		t.Fatal(err)
	}
	if err := Set(ctx, dir, "example", "", themePrefix+"desktop", json.RawMessage("true")); err != nil {
		t.Fatal(err)
	}
	z, a := themePack("z.ocean"), themePack("desktop")
	for _, p := range []vstheme.Pack{z, a} {
		if err := PutTheme(ctx, dir, p); err != nil {
			t.Fatal(err)
		}
	}
	check(a, z)
	if got, err := ThemePacks(ctx, t.TempDir()); err != nil || got == nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	a.Version = "1.0.0"
	a.Themes = a.Themes[:1]
	if err := PutTheme(ctx, dir, a); err != nil {
		t.Fatal(err)
	}
	check(a, z)
	for _, id := range []string{"*", "' OR 1=1 --", a.ID, a.ID} {
		if err := RemoveTheme(ctx, dir, id); err != nil {
			t.Fatal(err)
		}
	}
	check(z)
	var prefs map[string]string
	if err := Read(dir, "desktop", &prefs); err != nil || prefs["Theme"] != "dark" {
		t.Fatal(prefs, err)
	}
	if got, ok, err := Get(ctx, dir, "example", "", themePrefix+"desktop"); err != nil || !ok || string(got) != "true" {
		t.Fatal(got, ok, err)
	}
}

func TestThemeValidation(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	good := themePack("keep")
	if err := PutTheme(ctx, dir, good); err != nil {
		t.Fatal(err)
	}
	bad := themePack(good.ID)
	bad.Themes[0].Colors["editor.background"] = "url(file:///invalid)"
	if err := PutTheme(ctx, dir, bad); err == nil {
		t.Fatal("invalid replacement accepted")
	}
	db, err := open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	bad.ID = "invalid"
	for id, value := range map[string]any{"invalid": bad, "forged": good, "broken": nil} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if id == "broken" {
			data = []byte("{")
		}
		if _, err := db.Exec("INSERT INTO host_state(key,value) VALUES(?,?)", themePrefix+id, data); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := ThemePacks(ctx, dir); err != nil || !reflect.DeepEqual(got, []vstheme.Pack{good}) {
		t.Fatal(got, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, readErr := ThemePacks(canceled, dir)
	for _, err := range []error{readErr, PutTheme(canceled, dir, good), RemoveTheme(canceled, dir, good.ID)} {
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
}

func TestConcurrentThemeWrites(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	const writers = 8
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			id := fmt.Sprintf("pack-%d", i)
			if err := PutTheme(ctx, dir, themePack(id)); err != nil {
				t.Error(err)
			}
			p := themePack("shared")
			p.Version, p.Themes[0].Label = id, id
			if err := PutTheme(ctx, dir, p); err != nil {
				t.Error(err)
			}
			got, err := ThemePacks(ctx, dir)
			if err != nil || len(got) == 0 {
				t.Error(got, err)
				return
			}
			shared := got[len(got)-1]
			if shared.ID != "shared" || shared.Version != shared.Themes[0].Label {
				t.Errorf("incomplete update: %+v", shared)
			}
		})
	}
	wg.Wait()
	if got, err := ThemePacks(ctx, dir); err != nil || len(got) != writers+1 {
		t.Fatal(got, err)
	}
}
