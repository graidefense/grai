package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIconOfAnEarlierVersion(t *testing.T) {
	setupApp(t, &model{})
	refreshIcon()
	if exists(launcherFile()) {
		t.Fatal("made a menu entry nobody asked for")
	}
	mkdir(filepath.Dir(launcherFile()))
	os.WriteFile(launcherFile(), []byte("[Desktop Entry]\nExec=\"/x/grai\" window\nIcon=drive-removable-media-usb\n"), 0o644)
	refreshIcon()
	if got := read(t, launcherFile()); got != "[Desktop Entry]\nExec=\"/x/grai\" window\nIcon="+iconFile()+"\n" || !exists(iconFile()) {
		t.Fatal(got)
	}
}

func TestGsettingsText(t *testing.T) {
	if got := variant(quote("/home/p/a b/grai") + " window"); got != `"'/home/p/a b/grai' window"` {
		t.Error(got)
	}
	if got := variant(`a"b\c`); got != `"a\"b\\c"` {
		t.Error(got)
	}
}

func TestGnomeKeyList(t *testing.T) {
	for in, want := range map[string]string{"@as []": "['/g/']", "['/a/']\n": "['/a/', '/g/']", "['/a/', '/g/']": "['/a/', '/g/']"} {
		if got := addKey(in, "/g/"); got != want {
			t.Error(got)
		}
	}
}
