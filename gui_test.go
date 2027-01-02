// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"crypto/sha256"
	"image"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"testing"
	"time"
)

type fakePlatform struct {
	clip   string
	files  []string
	folder string
	shown  string
	save   string
}

func (f *fakePlatform) Wake()                                   {}
func (f *fakePlatform) Clipboard() string                       { return f.clip }
func (f *fakePlatform) SetClipboard(s string)                   { f.clip = s }
func (f *fakePlatform) PickFolder(string, string) string        { return f.folder }
func (f *fakePlatform) PickFiles(string, string, bool) []string { return f.files }
func (f *fakePlatform) SaveFile(string, string, string) string  { return f.save }
func (f *fakePlatform) Reveal(p string) error                   { f.shown = p; return nil }

// screen drives the interface like somebody at the computer.
type screen struct {
	t    *testing.T
	g    *Gui
	pf   *fakePlatform
	x, y int
	held bool
}

func testFont(t *testing.T, names ...string) *Font {
	for _, n := range names {
		for _, d := range []string{`C:\Windows\Fonts`, "/usr/share/fonts/truetype/liberation", "/usr/share/fonts/truetype/dejavu"} {
			if f, err := loadFont(filepath.Join(d, n)); err == nil {
				return f
			}
		}
	}
	t.Skip("no font")
	return nil
}

func newScreen(t *testing.T, a *App, w, h int, k float64) *screen {
	pf := &fakePlatform{}
	u := NewUI(pf, testFont(t, "segoeui.ttf", "LiberationSans-Regular.ttf"), testFont(t, "segoeuib.ttf", "LiberationSans-Bold.ttf"),
		testFont(t, "consola.ttf", "LiberationMono-Regular.ttf"))
	u.k = k
	u.Canvas = NewCanvas(w, h)
	u.seen, u.labels = map[string]Rect{}, map[string]Rect{}
	s := &screen{t: t, g: NewGui(a, u, &Player{}), pf: pf}
	s.step(Input{})
	return s
}

func (s *screen) step(in Input) {
	s.t.Helper()
	if !in.Down && !in.Up && !in.Held && in.X == 0 && in.Y == 0 {
		in.X, in.Y = s.x, s.y
	}
	s.held = in.Held
	s.g.Step(in)
	for i := 0; s.g.busy != nil; i++ {
		time.Sleep(2 * time.Millisecond)
		s.g.Step(Input{X: s.x, Y: s.y, Held: s.held})
		if i > 20000 {
			s.t.Fatal("still busy")
		}
	}
	s.g.Step(Input{X: s.x, Y: s.y, Held: s.held})
}

func (s *screen) at(r Rect) { s.x, s.y = r.X+r.W/2, r.Y+r.H/2 }

func (s *screen) press(double bool) {
	s.t.Helper()
	s.step(Input{X: s.x, Y: s.y, Down: true, Held: true, Double: double})
	s.step(Input{X: s.x, Y: s.y, Up: true})
}

func (s *screen) click(id string) {
	s.t.Helper()
	r, ok := s.g.seen[id]
	if !ok {
		s.shot("fail")
		s.t.Fatalf("nothing is called %q", id)
	}
	s.at(r)
	s.press(false)
}

func (s *screen) label(text string) {
	s.t.Helper()
	r, ok := s.g.labels[text]
	if !ok {
		s.shot("fail")
		s.t.Fatalf("no text %q", text)
	}
	s.x, s.y = r.X+3, r.Y+r.H/2
	s.press(false)
}

func (s *screen) sees(text string) {
	s.t.Helper()
	for l := range s.g.labels {
		if strings.Contains(l, text) {
			return
		}
	}
	s.shot("fail")
	s.t.Errorf("no text with %q", text)
}

func (s *screen) typing(text string) { s.t.Helper(); s.step(Input{Text: text}) }
func (s *screen) key(k Key)          { s.t.Helper(); s.step(Input{Key: k}) }
func (s *screen) ctrl(c string)      { s.t.Helper(); s.step(Input{Key: KeyLetter, Text: c, Ctrl: true}) }

// fill puts a text into a field.
func (s *screen) fill(id, text string) {
	s.t.Helper()
	s.click(id)
	s.ctrl("a")
	if text == "" {
		s.key(KeyDelete)
	} else {
		s.typing(text)
	}
}

func (s *screen) shot(name string) {
	dir := os.Getenv("SHOTS")
	if dir == "" {
		return
	}
	c := s.g.Canvas
	im := image.NewNRGBA(image.Rect(0, 0, c.W, c.H))
	for i, p := range c.Pix {
		im.Pix[4*i], im.Pix[4*i+1], im.Pix[4*i+2], im.Pix[4*i+3] = uint8(p>>16), uint8(p>>8), uint8(p), 255
	}
	var b bytes.Buffer
	(&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, im)
	os.WriteFile(filepath.Join(dir, name+".png"), b.Bytes(), 0o644)
}

func (s *screen) find(id, text string) {
	s.t.Helper()
	s.fill(id, text)
}

func (s *screen) menu(id, item string) {
	s.t.Helper()
	s.click(id)
	s.label(item)
}

func (s *screen) edits(n int) {
	s.t.Helper()
	if got := len(s.g.app.edits); got != n {
		s.shot("fail")
		s.t.Fatalf("%d changes, want %d", got, n)
	}
}

func (s *screen) wheel(n float64) { s.t.Helper(); s.step(Input{X: s.x, Y: s.y, Wheel: n}) }

func (s *screen) drag(dx, dy int, right bool) {
	s.t.Helper()
	s.step(Input{X: s.x, Y: s.y, Down: true, Held: true, Right: right})
	for i := 1; i <= 4; i++ {
		s.step(Input{X: s.x + dx*i/4, Y: s.y + dy*i/4, Held: true, Right: right})
	}
	s.step(Input{X: s.x + dx, Y: s.y + dy, Up: true, Right: right})
}

func tree(t *testing.T, dir string) map[string][32]byte {
	m := map[string][32]byte{}
	l, _ := os.ReadDir(dir)
	for _, e := range l {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		m[e.Name()] = sha256.Sum256(b)
	}
	return m
}

func writePicture(t *testing.T, path string, size int) {
	im := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i := range im.Pix {
		im.Pix[i] = []byte{20, 70, 220, 255}[i&3]
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, im); err != nil {
		t.Fatal(err)
	}
}

// TestWalk does what a modder does, from the first screen to a restored game.
func TestWalk(t *testing.T) {
	a := testApp(t, "IronMan.pkg", "CoreGameCode.pkg", "CISST_English.pkg", "UI_Global.pkg", "hud_FX.fsb", "music.fsb", "menu_music.fsb", "DVD_FlyingBase.pkg")
	before := tree(t, a.game)
	s := newScreen(t, a, 1600, 940, 1)
	g := s.g
	s.shot("01-home")
	s.pf.folder = a.game
	s.click("open game")
	s.sees("Select a package")
	s.label("IronMan.pkg")
	s.sees("Select an object")

	// A model.
	s.find("search objects", "IronManModel")
	s.label("IronManModel")
	s.sees("8432 vertices, 10364 triangles")
	s.at(g.seen["model"])
	s.drag(160, 30, false)
	s.drag(40, 20, true)
	s.wheel(3)
	s.shot("02-mesh")
	s.click("mode/With edges")
	s.click("bones")
	s.click("part/1")
	s.shot("03-edges")
	s.menu("export", "OBJ")
	s.sees("Saved ")
	// The note lies on the model, but the click is for its button.
	cam := func() [6]float64 {
		v := g.panel.mesh
		return [6]float64{v.yaw, v.pitch, v.dist, v.mid[0], v.mid[1], v.mid[2]}
	}
	view := cam()
	s.click("toast/show")
	if !strings.HasSuffix(s.pf.shown, "IronManModel.obj") || !exists(s.pf.shown) {
		t.Errorf("shown: %q", s.pf.shown)
	}
	s.at(g.seen["toast/show"])
	s.y -= 18 // Beside the button.
	s.drag(-9, 0, false)
	s.wheel(3)
	if cam() != view {
		t.Error("the model moved under the note")
	}
	s.click("toast/close")
	if _, ok := g.seen["toast/close"]; ok {
		t.Error("the note did not close")
	}

	// A texture.
	pic := filepath.Join(t.TempDir(), "blue.png")
	writePicture(t, pic, 1024)
	s.find("search objects", "SHD_diffuse")
	s.label("IronMan_SHD_diffuse")
	s.shot("04-texture")
	s.pf.files = []string{pic}
	s.click("import")
	s.edits(1)
	s.shot("05-texture-new")
	s.find("search objects", "IronManModel")
	s.label("IronManModel")
	s.shot("06-mesh-blue")

	// Numbers.
	s.click("object/Raw")
	s.click("word/4")
	s.shot("07-word")
	s.key(KeyEscape)
	s.find("search objects", "")

	// A script.
	s.label("CoreGameCode.pkg")
	s.menu("kind", "Script")
	s.label(g.pk.objs[0].o.Name)
	s.shot("08-script")
	s.at(g.seen["script"])
	s.press(false)
	s.step(Input{Key: KeyHome, Ctrl: true})
	s.typing("-- hello")
	s.key(KeyEnter)
	s.shot("09-script-new")
	s.click("page/Text")
	s.sees("has changes that are not saved")
	s.shot("10-leave")
	s.click("dialog/Save")
	s.edits(2)
	s.shot("11-text")
	s.click("page/Settings")
	s.shot("12-settings")

	// Every asset page opens something.
	for _, p := range []string{"Textures", "Materials", "Meshes", "Scripts", "Settings", "Text"} {
		s.click("page/" + p)
		for id := range g.seen {
			if strings.HasSuffix(id, "/check/3") {
				r := g.seen[id]
				s.x, s.y = r.X+r.W+60, r.Y+r.H/2
				s.press(false)
				break
			}
		}
		if p == "Materials" {
			s.label(g.assets[pageMaterials].rows[2].O.Name)
		}
		if g.panel == nil {
			t.Errorf("%s: nothing opened", p)
		}
		s.shot("13-" + p)
	}

	// Sounds.
	s.click("page/Sounds")
	s.label("music.fsb")
	s.label(g.snd.sounds[0].Name)
	s.shot("14-sound")
	s.label("hud_FX.fsb")
	s.label(g.snd.sounds[2].Name)
	s.click("export sound")
	s.shot("15-sound")

	// A patch.
	s.click("page/Create game patch")
	s.click("create patch")
	s.click("mod name")
	s.typing("Blue armor")
	s.click("mod author")
	s.typing("Me")
	s.shot("16-patch")
	s.click("dialog/Create patch")
	s.shot("17-mods")
	if len(a.installed.Mods) != 1 {
		t.Fatal("the patch is not in the list")
	}
	s.click("mod/0/open")
	s.click("install")
	s.shot("18-report")
	s.click("dialog/Close")
	s.sees("2 file(s) of the game are patched now")
	after := tree(t, a.game)
	for f, h := range before {
		if want := f == "IronMan.pkg" || f == "CoreGameCode.pkg"; (after[f] != h) != want {
			t.Errorf("%s changed: %v", f, after[f] != h)
		}
	}
	s.shot("19-installed")
	s.click("restore")
	s.click("dialog/Restore")
	s.click("dialog/Close")
	for f, h := range tree(t, a.game) {
		if before[f] != h {
			t.Errorf("%s is not the original again", f)
		}
	}
	s.click("close game")
	s.menu("theme", "Light theme")
	s.shot("20-light")
}

// TestEdits changes numbers, text, sounds and models in the window.
func TestEdits(t *testing.T) {
	a := testApp(t, "IronMan.pkg", "CoreGameCode.pkg", "CISST_English.pkg", "music.fsb", "DVD_FlyingBase.pkg")
	s := newScreen(t, a, 1900, 1200, 1.5)
	g := s.g
	s.pf.folder = a.game
	s.click("open game")
	s.shot("30-large")
	first := func(typ string) string {
		for i, p := range g.panel.props {
			if p.Type == typ && p.Key != "" {
				s.fill("search props", p.Name)
				if _, ok := g.seen["prop/"+itoa(i)]; ok {
					return "prop/" + itoa(i)
				}
				if _, ok := g.seen["prop/"+itoa(i)+"/0"]; ok {
					return "prop/" + itoa(i)
				}
			}
		}
		t.Fatal("no property of type " + typ)
		return ""
	}
	value := func(id string) string { return propText(g.panel.props[atoi(strings.Split(id, "/")[1])].Value) }

	s.click("page/Text")
	s.label("StringTable_HUD_UI_English")
	id := first("string")
	s.fill(id, "Привет, h\u00e9llo")
	s.key(KeyEnter)
	if value(id) != "Привет, h\u00e9llo" {
		t.Errorf("text is %q", value(id))
	}
	s.edits(1)
	s.shot("31-text")

	s.click("page/Settings")
	s.label("NuclearBaseRegistry")
	id = first("float")
	s.fill(id, "12.5")
	s.key(KeyTab)
	if value(id) != "12.5" {
		t.Errorf("float is %q", value(id))
	}
	s.edits(2)
	s.fill(id, "abc")
	s.key(KeyEnter)
	s.sees("This is not a number")
	if value(id) != "12.5" {
		t.Errorf("float is %q after a wrong one", value(id))
	}
	s.shot("32-props")
	s.click("revert")
	s.edits(1)

	// A place in the level.
	s.click("page/Create game patch")
	s.label("DVD_FlyingBase.pkg")
	s.menu("kind", "Entities")
	with := func(typ string) {
		s.fill("search objects", "")
		for _, x := range g.pk.objs {
			l, _ := a.Props(g.pk.p, x.o)
			for _, p := range l {
				if p.Type == typ {
					s.fill("search objects", x.o.Name)
					s.label(x.o.Name)
					return
				}
			}
		}
		t.Fatal("no object with " + typ)
	}
	with("bool")
	id = first("bool")
	old := value(id)
	r := g.seen[id]
	s.x, s.y = r.X+5, r.Y+r.H/2
	s.press(false)
	if value(id) == old {
		t.Error("the switch did not change")
	}
	s.click("revert")
	s.edits(1)
	with("matrix")
	id = first("matrix")
	s.fill(id+"/1", "77")
	s.key(KeyEnter)
	if v := strings.Fields(value(id)); v[13] != "77" {
		t.Error("the place did not change", v)
	}
	s.shot("33-entity")
	s.click(id + "/all")
	s.shot("34-matrix")
	s.fill("matrix/12", "5")
	s.click("dialog/Change")
	if v := strings.Fields(value(id)); v[12] != "5" || v[13] != "77" {
		t.Error("the place did not change", v)
	}
	s.edits(2)

	// One raw number, and a way back.
	s.click("object/Raw")
	s.click("word/8")
	s.menu("word kind", "Whole number")
	s.fill("word value", "258")
	s.key(KeyEnter)
	if b := g.panel.raw[8:12]; b[2] != 1 || b[3] != 2 {
		t.Error("the word did not change", b)
	}
	s.click("revert")
	s.edits(1)

	// Drop files where they belong.
	pic := filepath.Join(t.TempDir(), "small.png")
	writePicture(t, pic, 64)
	s.click("page/Textures")
	s.menu("assets1/package", "IronMan.pkg")
	s.label("IronMan_SHD_diffuse")
	s.step(Input{Drop: []string{pic}})
	s.click("dialog/Resize to 1024 x 1024")
	s.shot("35-dropped")
	s.edits(2)
	s.click("page/Sounds")
	s.label("music.fsb")
	for _, x := range g.snd.sounds {
		if x.Channels > 2 {
			s.label(x.Name)
			break
		}
	}
	s.shot("36-channels")
	b := g.snd.sounds
	s.label(b[0].Name)
	mp3, err := a.ExportSound("music.fsb", b[0].Index)
	if err != nil {
		t.Fatal(err)
	}
	s.label(b[1].Name)
	s.pf.files = []string{mp3}
	s.click("import mp3")
	s.edits(3)
	if e := a.edit("music.fsb", b[1].Index); e == nil || e.Size == 0 {
		t.Error("the sound did not change")
	}
	s.shot("37-mp3")
	s.click("revert sound")
	s.edits(2)
	s.click("close game")
}

// TestSuit makes a new suit for the recompiled game out of a package.
func TestSuit(t *testing.T) {
	a := testApp(t, "IronMan_TinCan.pkg", "IronMan_Classic.pkg", "CoreGameCode.pkg")
	s := newScreen(t, a, 1600, 940, 1)
	g, game := s.g, a.game
	before := tree(t, game)
	port := t.TempDir()
	if d := os.Getenv("SUITS"); d != "" {
		port = d
	}
	pic := filepath.Join(t.TempDir(), "gold.png")
	writePicture(t, pic, 1024)
	film := filepath.Join(t.TempDir(), "Gold.sfd")
	os.WriteFile(film, []byte("film"), 0o644)
	s.step(Input{Drop: []string{filepath.Join(game, "CoreGameCode.pkg")}})
	if _, ok := g.seen["save suit"]; ok {
		t.Error("the game code is not a suit")
	}
	s.step(Input{Drop: []string{filepath.Join(game, "IronMan_TinCan.pkg")}})
	s.fill("search objects", "SHD_diffuse")
	s.label("IronMan_TinCan_SHD_diffuse")
	s.pf.files = []string{pic}
	s.click("import")
	s.edits(1)
	s.click("save suit")
	s.typing("GoldMarkI")
	s.click("dialog/Save suit")
	s.sees("Choose the folder of Iron Man Recomp first")
	s.fill("suit description", "The first armor,  in gold")
	s.menu("suit stat/0", "Hulkbuster (5)")
	s.menu("suit stat/4", "Mark III (3)")
	s.menu("suit stat/2", "Silver Centurion (3)")
	s.menu("suit ability", "Stealth")
	s.pf.folder = port
	s.click("suit browse")
	s.click("suit film shine")
	s.click("suit film shine")
	s.click("film preview")
	if g.film == nil || g.film.f.Video.Len() != 180 {
		t.Fatal("no preview of the film")
	}
	s.waitFor("picture", func() bool { g.film.mu.Lock(); defer g.film.mu.Unlock(); return g.film.has > 20 })
	s.shot("49-suit-preview")
	s.click("dialog/Close")
	s.click("still show")
	s.shot("48-hologram")
	s.click("dialog/Save picture")
	s.sees("Saved ")
	s.click("dialog/Close")
	s.shot("50-suit")
	s.click("dialog/Save suit")
	s.sees("Saved ")
	dir := filepath.Join(port, "Suits", "GoldMarkI")
	text := func(n string) string {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if x := text("suit.txt"); x != "GoldMarkI\r\nThe first armor, in gold\r\n" {
		t.Errorf("suit.txt is %q", x)
	}
	for _, x := range []string{"Film = IronMan_GoldMarkI.sfd", "Armor = Hulkbuster", "Repulsors = Classic Mark I", "PowerSystem = Silver Centurion", "AuxiliaryWeapon = Classic Mark I", "Thrusters = Mark III", "\nSpecial = Stealth"} {
		if !strings.Contains(text("suit.ini"), x+"\r\n") {
			t.Errorf("suit.ini has no %q", x)
		}
	}
	made := filepath.Join(dir, "IronMan_GoldMarkI.sfd")
	if f, err := OpenFilm(made); err != nil {
		t.Fatal(err)
	} else {
		// The film has the changed texture, front and side differ, and it closes.
		front, side, end := filmPicture(t, f, 0), filmPicture(t, f, 22), filmPicture(t, f, 170)
		if a, b := psnr(front, side, 1), psnr(front, end, 1); a > b-3 || a > 25 {
			t.Error("the suit does not turn:", a, b)
		}
	}
	p, err := OpenPackage(filepath.Join(dir, "IronMan_GoldMarkI.pkg"))
	if err != nil {
		t.Fatal(err)
	}
	im, err := a.Picture(p, p.ByName["IronMan_TinCan_SHD_diffuse"], -1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if c := im.NRGBAAt(500, 500); c.B < 200 || c.R > 40 {
		t.Error("the picture is not the new one", c)
	}
	pkgs := func() string {
		l, _ := filepath.Glob(filepath.Join(port, "Suits", "*", "*.pkg"))
		for i := range l {
			if b, err := os.ReadFile(strings.TrimSuffix(l[i], ".pkg") + ".png"); err != nil {
				t.Error(l[i], "has no picture")
			} else if x, err := readPicture(b); err != nil || x.im.Rect.Dx() != holoW || x.im.Rect.Dy() != holoH {
				t.Error("the picture of", l[i], "is wrong", err)
			}
			if all, _ := filepath.Glob(filepath.Join(filepath.Dir(l[i]), "*.png")); len(all) != 1 {
				t.Error("the pictures are", all)
			}
			l[i] = filepath.Base(filepath.Dir(l[i])) + "/" + filepath.Base(l[i])
		}
		return strings.Join(l, " ")
	}
	// The same suit again knows its settings, and can get a film and another file name.
	s.click("save suit")
	s.pf.files = []string{film}
	s.click("suit film made/A film file")
	s.click("film browse")
	for _, bad := range []string{"IronMan_TinCan", "ironman.pkg", "a b", "..", "con", strings.Repeat("x", 39)} {
		s.fill("suit file", bad)
		s.click("dialog/Save suit")
		if len(g.dialogs) != 1 {
			t.Fatalf("%q is taken as a file name", bad)
		}
	}
	s.fill("suit file", "IronMan_TinCanGold")
	s.click("dialog/Save suit")
	s.sees("Replace this suit?")
	s.click("dialog/Replace")
	s.sees("Saved ")
	if x := text("suit.ini"); !strings.Contains(x, "Film = Gold.sfd\r\n") || !strings.Contains(x, "Armor = Hulkbuster\r\n") || text("Gold.sfd") != "film" {
		t.Errorf("the second suit.ini is %q", x)
	}
	if x := pkgs(); x != "GoldMarkI/IronMan_TinCanGold.pkg" {
		t.Error("the suits are", x)
	}
	if exists(made) {
		t.Error("the film of the old package is still there")
	}
	// A second suit cannot have the file name of the first, nor a bad folder.
	s.step(Input{Drop: []string{filepath.Join(game, "IronMan_Classic.pkg")}})
	s.click("save suit")
	s.typing("Other")
	s.fill("suit file", "ironman_tincangold.pkg")
	s.click("dialog/Save suit")
	s.sees("The suit in GoldMarkI has a package named")
	s.shot("51-clash")
	s.fill("suit file", "")
	for _, bad := range []string{"con", "...", " "} {
		s.fill("suit name", bad)
		s.click("dialog/Save suit")
		if l, _ := os.ReadDir(filepath.Join(port, "Suits")); len(l) != 1 {
			t.Errorf("%q made a folder", bad)
		}
	}
	s.fill("suit name", "Plain")
	s.click("dialog/Save suit")
	s.sees("Saved ")
	dir = filepath.Join(port, "Suits", "Plain")
	if x := pkgs(); x != "GoldMarkI/IronMan_TinCanGold.pkg Plain/IronMan_Plain.pkg" {
		t.Error("the suits are", x)
	}
	// The package that is open is never replaced by its own suit.
	s.step(Input{Drop: []string{filepath.Join(dir, "IronMan_Plain.pkg")}})
	s.click("save suit")
	s.typing("Plain")
	s.fill("suit file", "IronMan_New")
	s.click("dialog/Save suit")
	s.click("dialog/Replace")
	s.sees("This would replace the package that is open")
	s.key(KeyEscape)
	if x := text("suit.ini"); !strings.Contains(x, "\n; Special = Shield") || !strings.Contains(x, "Armor = Classic\r\nRepulsors = Classic\r\n") {
		t.Errorf("the plain suit.ini is %q", x)
	}
	s.click("close game")
	s.pf.folder = game
	s.click("open game")
	s.label("IronMan_Classic.pkg")
	if _, ok := g.seen["save suit"]; !ok {
		t.Error("no way to save a suit with a game open")
	}
	for f, h := range tree(t, game) {
		if before[f] != h {
			t.Errorf("%s changed", f)
		}
	}
}

// The numbers of the suits are those in the menu of the game.
func TestSuitStats(t *testing.T) {
	a := testApp(t, "CoreGameCode.pkg")
	p := a.pkg("CoreGameCode.pkg")
	l, err := a.Props(p, p.ByName["SidecarRegistry"])
	if err != nil {
		t.Fatal(err)
	}
	films := map[string][]int{}
	var now []int
	for _, x := range l {
		switch {
		case x.Name == "DisplayStats":
			if len(now) != 5 {
				now = nil
			}
		case x.Name == "Value" && x.Type == "int" && len(now) < 5:
			now = append(now, int(x.Value.(int32)))
		case x.Name == "MovieName":
			films[propText(x.Value)] = now
			now = nil
		}
	}
	for _, x := range suits[:7] {
		if n := films[x.film]; len(n) < 5 || [5]int(n[len(n)-5:]) != x.stats {
			t.Errorf("%s has %v, the game %v", x.label, x.stats, n)
		}
	}
}

// TestSingle opens one package, changes it and saves copies.
func TestSingle(t *testing.T) {
	a := testApp(t, "IronMan.pkg", "CoreGameCode.pkg", "DVD_FlyingBase.pkg")
	game := a.game
	s := newScreen(t, a, 1600, 940, 1)
	g := s.g
	before := tree(t, game)
	dir := t.TempDir()
	file := filepath.Join(game, "IronMan.pkg")
	s.shot("40-home")
	s.pf.files = []string{file}
	s.click("open package")
	s.sees("Select an object")
	for _, id := range []string{"create patch", "packages", "page/Sounds", "page/Install patches"} {
		if _, ok := g.seen[id]; ok {
			t.Errorf("%s is there without a game", id)
		}
	}
	s.shot("41-single")
	pic := filepath.Join(dir, "blue.png")
	writePicture(t, pic, 1024)
	s.fill("search objects", "SHD_diffuse")
	s.label("IronMan_SHD_diffuse")
	s.pf.files = []string{pic}
	s.click("import")
	s.edits(1)
	s.pf.save = file
	s.click("save copy")
	s.sees("This is the package that is open")
	s.pf.save = ""
	s.click("save copy") // Canceled.
	s.pf.save = filepath.Join(dir, "out", "Blue")
	s.click("save copy")
	s.sees("Saved ")
	s.shot("42-saved")
	for f, h := range tree(t, game) {
		if before[f] != h {
			t.Errorf("%s changed", f)
		}
	}
	x, err := OpenPackage(file)
	if err != nil {
		t.Fatal(err)
	}
	y, err := OpenPackage(filepath.Join(dir, "out", "Blue.pkg"))
	if err != nil {
		t.Fatal(err)
	}
	var diff []string
	for i, o := range x.Objects {
		b, _ := x.Read(o)
		c, err := y.Read(y.Objects[i])
		if err != nil || !bytes.Equal(b, c) {
			diff = append(diff, o.Name)
		}
	}
	if len(diff) != 1 || diff[0] != "IronMan_SHD_diffuse_StreamingSurfaces0" {
		t.Error("the copy differs in", diff)
	}

	// The changes are still there next time, but not in the game or in the copy.
	s.click("close game")
	s.sees("IronMan.pkg")
	s.click("recent/0")
	s.edits(1)
	s.step(Input{Drop: []string{filepath.Join(dir, "out", "Blue.pkg")}})
	s.edits(0)
	if a.single != filepath.Join(dir, "out", "Blue.pkg") {
		t.Error("the copy did not open:", a.single)
	}
	// Another file in its place: old changes do not fit any more.
	s.fill("search objects", "SHD_diffuse")
	s.label("IronMan_SHD_diffuse")
	s.pf.files = []string{filepath.Join(dir, "red.png")}
	im := image.NewNRGBA(image.Rect(0, 0, 1024, 1024))
	for i := range im.Pix {
		im.Pix[i] = []byte{250, 10, 10, 255}[i&3]
	}
	f, _ := os.Create(s.pf.files[0])
	png.Encode(f, im)
	f.Close()
	s.click("import")
	s.edits(1)
	if err := copyFile(file, a.single); err != nil {
		t.Fatal(err)
	}
	s.pf.save = filepath.Join(dir, "no.pkg")
	s.click("save copy")
	s.sees("changed or moved by something else")
	s.step(Input{Drop: []string{a.single}})
	s.edits(0)
	s.sees("old change(s) were left out")

	// Values of entities have names, thanks to the game code beside the package.
	s.step(Input{Drop: []string{filepath.Join(game, "DVD_FlyingBase.pkg")}})
	s.menu("kind", "Entities")
	s.label("WORLD_FlyingBase_gameplay_ELEMS")
	s.fill("search props", "worldMatrix")
	s.sees("UnitSpawner")
	s.shot("43-entities")

	// A script that is not saved goes into the copy too.
	s.step(Input{Drop: []string{filepath.Join(game, "CoreGameCode.pkg")}})
	s.menu("kind", "Script")
	s.label(g.pk.objs[0].o.Name)
	s.at(g.seen["script"])
	s.press(false)
	s.typing("--x")
	s.pf.save = filepath.Join(dir, "Core.pkg")
	s.click("save copy")
	s.click("dialog/Save")
	s.edits(1)
	if y, err := OpenPackage(s.pf.save); err != nil {
		t.Error(err)
	} else if b, _ := y.Read(y.Objects[a.edits[0].Index]); !bytes.Contains(b, []byte("--x")) {
		t.Error("the script is not in the copy")
	}
	s.shot("44-script")
	s.click("discard")
	s.click("dialog/Discard")
	s.edits(0)

	// With a game open, one package can be saved too.
	s.click("close game")
	s.pf.folder = game
	s.click("open game")
	s.edits(0)
	s.label("IronMan.pkg")
	s.pf.save = filepath.Join(dir, "same.pkg")
	s.click("save copy")
	if tree(t, filepath.Dir(s.pf.save))["same.pkg"] != before["IronMan.pkg"] {
		t.Error("a copy without changes is not the same")
	}
	s.shot("45-game")
	s.pf.save = filepath.Join(game, "DVD_FlyingBase.pkg")
	s.click("save copy")
	s.sees("This would replace a package of the open game")
	for f, h := range tree(t, game) {
		if before[f] != h {
			t.Errorf("%s changed", f)
		}
	}
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = 10*n + int(c-'0')
	}
	return n
}

// TestMonkey clicks and types anything. Nothing may break.
func TestMonkey(t *testing.T) {
	a := testApp(t, "IronMan.pkg", "CoreGameCode.pkg", "CISST_English.pkg", "hud_FX.fsb", "DVD_FlyingBase.pkg")
	game := a.game
	original := tree(t, game)
	n := 1000
	if testing.Short() {
		n = 200
	}
	pic := filepath.Join(t.TempDir(), "p.png")
	writePicture(t, pic, 32)
	for seed := int64(1); seed <= 4; seed++ {
		rnd := rand.New(rand.NewSource(seed))
		s := newScreen(t, a, 1100, 700, []float64{1, 1.25, 1.5, 2}[seed-1])
		s.pf.folder = game
		last := ""
		func() {
			defer func() {
				if x := recover(); x != nil {
					s.shot("monkey")
					t.Fatalf("seed %d, after %s: %v\n%s", seed, last, x, debug.Stack())
				}
			}()
			for i := 0; i < n; i++ {
				if s.g.home {
					s.g.Canvas = NewCanvas(1100, 700)
					s.step(Input{})
					for len(s.g.dialogs) > 0 {
						s.key(KeyEscape)
					}
					s.pf.files = []string{filepath.Join(game, "DVD_FlyingBase.pkg")}
					s.click([]string{"open game", "open game", "open package"}[rnd.Intn(3)])
				}
				s.pf.files = [][]string{nil, {pic}, {"/nothing"}, {filepath.Join(game, "IronMan.pkg")}}[rnd.Intn(4)]
				s.pf.save = []string{"", filepath.Join(filepath.Dir(pic), "copy"), filepath.Join(game, "IronMan.pkg")}[rnd.Intn(3)]
				if a.single != "" && filepath.Base(a.single) != "IronMan.pkg" {
					s.pf.save = "" // Windows would ask before it replaces another file.
				}
				switch k := rnd.Intn(20); {
				case k < 11:
					var l []string
					for id := range s.g.seen {
						l = append(l, id)
					}
					sort.Strings(l)
					if len(l) == 0 {
						continue
					}
					last = l[rnd.Intn(len(l))]
					r := s.g.seen[last]
					s.x, s.y = r.X+rnd.Intn(r.W), r.Y+rnd.Intn(r.H)
					s.press(rnd.Intn(8) == 0)
				case k < 13:
					last = "a drag"
					s.x, s.y = rnd.Intn(s.g.Canvas.W), rnd.Intn(s.g.Canvas.H)
					s.drag(rnd.Intn(600)-300, rnd.Intn(600)-300, rnd.Intn(2) == 0)
				case k < 15:
					last = "a key"
					s.step(Input{Key: Key(rnd.Intn(int(KeyDelete)) + 1), Shift: rnd.Intn(4) == 0, Ctrl: rnd.Intn(4) == 0})
				case k < 17:
					last = "typing"
					s.typing([]string{"1", "-3.5", "a", "\u00e4", "end ", "\"", "999999999999"}[rnd.Intn(7)])
				case k < 18:
					last = "ctrl"
					s.ctrl(string("acvxzysf"[rnd.Intn(8)]))
				case k < 19:
					last = "the wheel"
					s.x, s.y = rnd.Intn(s.g.Canvas.W), rnd.Intn(s.g.Canvas.H)
					s.wheel(float64(rnd.Intn(21) - 10))
				default:
					last = "another size"
					s.g.Canvas = NewCanvas(200+rnd.Intn(1500), 150+rnd.Intn(900))
					s.step(Input{})
				}
			}
		}()
		s.shot("monkey-" + itoa(int(seed)))
	}
	// Whatever was installed, the original game has to come back.
	if err := a.OpenGame(game); err != nil {
		t.Fatal(err)
	}
	for i := range a.installed.Mods {
		a.installed.Mods[i].Enabled = false
	}
	if _, err := a.Apply(quiet); err != nil {
		t.Fatal(err)
	}
	for f, h := range tree(t, game) {
		if original[f] != h {
			t.Errorf("%s is not the original again", f)
		}
	}
}

func BenchmarkFrame(b *testing.B) {
	t := &testing.T{}
	a := testApp(t, "IronMan.pkg")
	s := newScreen(t, a, 3840, 2100, 1.5)
	s.pf.folder = a.game
	s.click("open game")
	s.label("IronMan.pkg")
	s.fill("search objects", "IronManModel")
	b.Run("objects", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			s.g.Step(Input{X: i % 900, Y: 500})
		}
	})
	s.label("IronManModel")
	b.Run("model", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			s.g.panel.mesh.Turn(3, 0)
			s.g.Step(Input{X: i % 900, Y: 500})
		}
	})
}

// TestRecentWorkspace uses synthetic paths. No extracted game is required.
func TestRecentWorkspace(t *testing.T) {
	for _, layout := range []struct {
		w, h int
		dpi  float64
	}{
		{1366, 700, 1},
		{1024, 600, 1.25},
		{1280, 640, 1.5},
	} {
		a := NewApp(t.TempDir())
		a.cfg.Working = "Workspace"
		s := newScreen(t, a, layout.w, layout.h, layout.dpi)
		for _, id := range []string{"open game", "open package", "open film", "set working", "theme", "find recent"} {
			if s.g.seen[id].H == 0 {
				t.Fatalf("%s missing at %dx%d", id, layout.w, layout.h)
			}
		}
		s.menu("theme", "ARC theme")
		if a.cfg.Theme != "arc" {
			t.Fatal("theme did not change")
		}
		s.shot("arc-home-" + itoa(layout.w))
		for i := 0; i < 24; i++ {
			path := filepath.Join("Demo", "Suit"+itoa(i)+".pkg")
			a.cfg.Recent = append(a.cfg.Recent, Recent{Path: path, Time: int64(24 - i)})
		}
		s.step(Input{})
		s.at(s.g.seen["recent/0"])
		s.wheel(-50)
		s.sees("Suit23.pkg")
		s.fill("find recent", "SUIT17")
		s.sees("Recent (1)")
		s.sees("Suit17.pkg")
		s.click("recent/0/pin")
		if !a.cfg.Recent[17].Pinned {
			t.Fatal("pin targeted the wrong entry")
		}
		s.fill("find recent", "missing")
		s.sees("No matching paths")
		s.key(KeyEscape)
		s.sees("Recent (24)")
		s.sees("Suit17.pkg")
		s.shot("arc-recent-" + itoa(layout.w))
		s.click("recent/0/remove")
		if len(a.cfg.Recent) != 23 || a.cfg.Recent[17].Path != filepath.Join("Demo", "Suit18.pkg") {
			t.Fatal("unexpected recent entry removed")
		}
	}
}

// TestAssetDivider exercises the browser without opening real game packages.
func TestAssetDivider(t *testing.T) {
	for _, scale := range []float64{1, 1.25, 1.5} {
		a := NewApp(t.TempDir())
		for _, name := range []string{"First.pkg", "Second.pkg"} {
			p := &Package{Name: name, Objects: []*Object{
				{Name: "Hull[Default_Material_Instance.DefaultShader]", Type: kMaterial << 16},
				{Name: "HullModel", Type: kModel << 16},
			}}
			a.packages = append(a.packages, p)
		}
		s := newScreen(t, a, 1366, 700, scale)
		g := s.g
		g.home, g.page = false, pageMeshes
		s.step(Input{})
		mesh := "assets" + itoa(pageMeshes)
		start := g.seen[mesh+"/split"]
		if start.W == 0 {
			t.Fatal("missing mesh divider")
		}
		s.at(start)
		s.drag(64, 0, false)
		moved := g.seen[mesh+"/split"]
		if moved.X != start.X+64 {
			t.Fatalf("mesh divider moved from %d to %d at scale %v", start.X, moved.X, scale)
		}
		s.click("page/Materials")
		s.sees("2 materials")
		s.sees("First")
		s.sees("Second")
		mat := "assets" + itoa(pageMaterials)
		s.menu(mat+"/package", "Second.pkg")
		s.sees("1 material")
		s.fill(mat+"/search", "missing")
		s.sees("No matches")
		s.click("page/Meshes")
		if g.seen[mesh+"/split"] != moved {
			t.Fatal("tab change lost the mesh split")
		}
		s.at(moved)
		s.press(true)
		if g.seen[mesh+"/split"] != start {
			t.Fatal("double-click did not restore automatic sizing")
		}
		if len(a.edits) != 0 || g.panel != nil {
			t.Fatal("resizing opened or edited an asset")
		}
	}
}

func TestPreviewControls(t *testing.T) {
	a := NewApp(t.TempDir())
	s := newScreen(t, a, 1366, 700, 1)
	g := s.g
	v := NewMeshView(&Model{Parts: []*MeshPart{{
		Positions: []float32{-1, -1, 0, 1, -1, 0, 0, 1, 0},
		Tris:      []uint32{0, 1, 2},
	}}})
	g.home, g.page = false, pageMeshes
	g.panel = &panel{g: g, p: &Package{Name: "Test.pkg"}, o: &Object{Name: "Triangle", Type: kModel << 16},
		tabs: []string{tabPreview}, tab: tabPreview, mesh: v}
	s.step(Input{})
	s.click("preview/grid")
	if v.style.grid {
		t.Fatal("grid is still enabled")
	}
	s.click("preview/bg")
	s.fill("preview/hex", "#345678")
	s.click("dialog/Apply")
	if v.style.background != 0x345678 || v.pix[0] != 0x345678 {
		t.Fatal("background change did not invalidate the preview")
	}
	s.click("preview/bg")
	s.click("preview/color/0")
	s.click("dialog/Cancel")
	if v.style.background != 0x345678 {
		t.Fatal("cancel changed the background")
	}
	r := g.seen["preview/light"]
	s.x, s.y = r.X, r.Y+r.H/2
	s.press(false)
	if v.style.light != 50 {
		t.Fatal("lighting slider did not reach its minimum")
	}
	v.Turn(20, 10)
	yaw, pitch := v.yaw, v.pitch
	s.click("preview/reset")
	if v.style != defaultPreview() || v.yaw != yaw || v.pitch != pitch || len(a.edits) > 0 {
		t.Fatal("reset should affect only preview settings")
	}
}

func TestPreviewLighting(t *testing.T) {
	v := &MeshView{style: defaultPreview()}
	n := [3]float64{0, -1, 0}
	if v.lighting(n) <= shade(n) {
		t.Fatal("default lighting should lift shadows")
	}
	v.style.light = 100
	if v.lighting(n) != shade(n) {
		t.Fatal("original light level changed")
	}
	for _, bad := range []string{"#123", "12345678", "xyzxyz", ""} {
		if _, ok := previewColor(bad); ok {
			t.Fatal("accepted invalid color", bad)
		}
	}
}

func TestRoundedCanvas(t *testing.T) {
	c := NewCanvas(30, 20)
	r := Rect{2, 2, 26, 16}
	c.rounded(r, 6, 0xffffff, 1, false, false)
	if c.Pix[2*c.W+2] != 0 || c.Pix[10*c.W+15] != 0xffffff {
		t.Fatal("bad corner or center coverage")
	}
	unclip := c.Clip(Rect{10, 5, 2, 2})
	c.rounded(r, 6, 0, 1, false, false)
	unclip()
	if c.Pix[5*c.W+10] != 0 || c.Pix[5*c.W+12] != 0xffffff {
		t.Fatal("rounded fill ignored clipping")
	}
}

func TestWorkspaceDividers(t *testing.T) {
	for _, scale := range []float64{1, 1.25} {
		a := NewApp(t.TempDir())
		a.game = t.TempDir()
		s := newScreen(t, a, 1366, 700, scale)
		g := s.g
		g.home = false
		for _, tc := range []struct {
			page int
			id   string
			dx   int
		}{
			{pagePackages, "files/split", 24},
			{pagePackages, "object list/split", 24},
			{pageSounds, "sound list/split", 24},
			{pageFilms, "film list/split", 24},
			{pageMods, "patch list/split", -24},
			{pagePackages, "single list/split", 24},
		} {
			if tc.id == "single list/split" {
				a.single = "Example.pkg"
				a.packages = []*Package{{Name: a.single}}
			}
			g.page = tc.page
			s.step(Input{})
			start := g.seen[tc.id]
			if start.W == 0 {
				t.Fatalf("missing divider %s", tc.id)
			}
			s.at(start)
			s.drag(tc.dx, 0, false)
			end := g.seen[tc.id]
			if end.X != start.X+tc.dx {
				t.Fatalf("%s at %v scale moved from %d to %d", tc.id, scale, start.X, end.X)
			}
			s.at(end)
			s.press(true)
			if g.seen[tc.id] != start {
				t.Fatalf("%s did not reset", tc.id)
			}
		}
		if len(a.edits) != 0 || len(g.dialogs) != 0 {
			t.Fatal("unexpected action during resize")
		}
	}
}

func TestPreferenceCompatibility(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	old := `{"theme":"arc","working":"Work","suits":"Suits","recent":[{"path":"Demo.pkg","pinned":true}]}`
	if err := os.WriteFile(path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	a := NewApp(dir)
	if a.cfg.Viewport != defaultPreview().saved() || len(a.cfg.Widths) != 0 {
		t.Fatal("old configuration did not get UI-04 defaults")
	}
	a.cfg.Viewport = savedViewport{Light: 175, Background: 0, Grid: false}
	a.cfg.Widths = map[string]float64{"models": .35, "films": -1, "files": 1.1}
	if err := a.save(); err != nil {
		t.Fatal(err)
	}
	cfg := NewApp(dir).cfg
	if cfg.Viewport != a.cfg.Viewport || len(cfg.Widths) != 1 || cfg.Widths["models"] != .35 {
		t.Fatal("lost black, disabled grid, or valid width")
	}
	if cfg.Theme != "arc" || cfg.Working != "Work" || cfg.Suits != "Suits" ||
		len(cfg.Recent) != 1 || !cfg.Recent[0].Pinned || cfg.Recent[0].Path != "Demo.pkg" {
		t.Fatal("existing settings changed")
	}
	a.cfg.Viewport = savedViewport{Light: 999, Background: 0x1000000, Grid: true}
	if err := a.save(); err != nil {
		t.Fatal(err)
	}
	if NewApp(dir).cfg.Viewport != defaultPreview().saved() {
		t.Fatal("invalid light or color survived loading")
	}
}

func TestPreferenceRestart(t *testing.T) {
	dir := t.TempDir()
	open := func() *screen {
		s := newScreen(t, NewApp(dir), 1366, 700, 1)
		s.g.home, s.g.page = false, pageMeshes
		s.step(Input{})
		return s
	}
	s := open()
	id := "assets" + itoa(pageMeshes) + "/split"
	start := s.g.seen[id]
	s.at(start)
	s.g.Step(Input{X: s.x, Y: s.y, Down: true, Held: true})
	s.g.Step(Input{X: s.x + 60, Y: s.y, Held: true})
	if _, err := os.Stat(s.g.app.cfgPath); !os.IsNotExist(err) {
		t.Fatal("saved a partial drag")
	}
	s.g.Step(Input{X: s.x + 60, Y: s.y, Up: true})
	if NewApp(dir).cfg.Widths["models"] == 0 {
		t.Fatal("divider not saved on release")
	}
	s.g.viewport = previewOptions{light: 185, background: 0x284967, grid: false}
	s.step(Input{})
	s = open()
	if s.g.viewport.light != 185 || s.g.viewport.background != 0x284967 || s.g.viewport.grid {
		t.Fatal("viewport did not survive restart")
	}
	if s.g.seen[id].X != start.X+60 {
		t.Fatal("divider did not survive restart")
	}
	s.at(s.g.seen[id])
	s.press(true)
	s.g.viewport = defaultPreview()
	s.step(Input{})
	s = open()
	if s.g.seen[id] != start || len(s.g.app.cfg.Widths) != 0 || s.g.viewport != defaultPreview() {
		t.Fatal("reset did not survive restart")
	}
}

// TestBonesRestart reopens the same configuration with a fresh mesh each time.
func TestBonesRestart(t *testing.T) {
	dir := t.TempDir()
	open := func(rigged bool) *screen {
		s := newScreen(t, NewApp(dir), 1366, 700, 1)
		g := s.g
		g.home, g.page = false, pageMeshes
		m := &Model{Parts: []*MeshPart{{
			Positions: []float32{-1, -1, 0, 1, -1, 0, 0, 1, 0},
			Tris:      []uint32{0, 1, 2},
		}}}
		if rigged {
			m.Bones = []Bone{{Parent: -1}}
		}
		g.panel = &panel{g: g, p: &Package{Name: "Test.pkg"}, o: &Object{Name: "Triangle", Type: kModel << 16},
			tabs: []string{tabPreview}, tab: tabPreview, mesh: NewMeshView(m)}
		s.step(Input{})
		return s
	}
	s := open(true)
	if s.g.panel.mesh.bones {
		t.Fatal("Bones should start off in a new profile")
	}
	s.g.viewport = previewOptions{light: 200, background: 0x888888, grid: false}
	s.step(Input{})
	s.click("bones")
	if !s.g.panel.mesh.bones || !NewApp(dir).cfg.ShowBones {
		t.Fatal("enabling Bones was not saved")
	}
	plain := open(false)
	if _, ok := plain.g.seen["bones"]; ok || !plain.g.app.cfg.ShowBones {
		t.Fatal("unrigged mesh exposed or cleared the Bones preference")
	}
	s = open(true)
	if !s.g.panel.mesh.bones || s.g.viewport.light != 200 || s.g.viewport.background != 0x888888 || s.g.viewport.grid {
		t.Fatal("unexpected viewport after restart")
	}
	s.click("bones")
	if open(true).g.panel.mesh.bones {
		t.Fatal("disabling Bones did not survive restart")
	}
}

func TestNavigationLayout(t *testing.T) {
	for _, scale := range []float64{1, 1.25, 1.5} {
		a := NewApp(t.TempDir())
		a.packages = []*Package{{Name: "First.pkg", Objects: []*Object{
			{Name: "HullModel", Type: kModel << 16},
		}}}
		s := newScreen(t, a, 1366, 700, scale)
		g := s.g
		g.home, g.page = false, pageMeshes
		s.step(Input{})
		for _, width := range []int{g.n(600), g.n(1366)} {
			widths, _, icons := g.tabLayout(pageNames, width, true)
			if icons != (width == g.n(1366)) {
				t.Fatalf("unexpected icon mode at width %d, scale %v", width, scale)
			}
			total := 0
			for _, w := range widths {
				total += w
			}
			if total > width {
				t.Fatalf("tabs need %d pixels, have %d", total, width)
			}
		}
		before := make(map[string]Rect)
		end := 0
		for _, name := range pageNames {
			id := "page/" + name
			r := g.seen[id]
			if r.W <= 0 || r.X < end || r.X+r.W > g.W {
				t.Fatalf("invalid tab %s at scale %v: %+v", id, scale, r)
			}
			before[id] = r
			end = r.X + r.W
		}
		s.click("page/Materials")
		for id, r := range before {
			if g.seen[id] != r {
				t.Fatalf("%s shifted after switching pages at scale %v", id, scale)
			}
		}
		s.click("page/Meshes")
		search := "assets" + itoa(pageMeshes) + "/search"
		s.fill(search, "missing")
		s.sees("No matches")
		s.fill(search, "Hull")
		s.sees("HullModel")
	}
}

func TestSceneControls(t *testing.T) {
	if arcIcon() == nil {
		t.Fatal("Windows icon did not decode")
	}
	dir := t.TempDir()
	s := newScreen(t, NewApp(dir), 1100, 680, 1)
	g := s.g
	g.home, g.page = false, pageMeshes
	v := NewMeshView(&Model{Parts: []*MeshPart{{
		Positions: []float32{-1, -1, 0, 1, -1, 0, 0, 1, 0},
		Tris:      []uint32{0, 1, 2},
	}}})
	g.panel = &panel{g: g, p: &Package{Name: "Test.pkg"}, o: &Object{Name: "Triangle", Type: kModel << 16},
		tabs: []string{tabPreview}, tab: tabPreview, mesh: v}
	s.step(Input{})
	s.click("preview/grid")
	s.click("preview/scene")
	path := filepath.Join(dir, "scene.png")
	writePicture(t, path, 32)
	s.pf.files = []string{path}
	s.click("scene/image")
	if v.backdrop == nil || v.pix[0] != 0x1446dc {
		t.Fatal("custom backdrop missing")
	}
	s.menu("scene/scale", "75%")
	s.click("scene/metal")
	s.click("scene/orbit")
	prefs := NewApp(dir).cfg.Viewport
	if prefs.Scale != 75 || !prefs.Metal || !prefs.Orbit || prefs.Grid {
		t.Fatalf("scene preferences not saved: %+v", prefs)
	}
	s.click("scene/clear")
	if v.backdrop != nil || v.pix[0] != uint32(v.style.background) {
		t.Fatal("clear did not restore the chosen color")
	}
	s.click("preview/reset")
	if v.style != defaultPreview() || len(g.app.edits) != 0 {
		t.Fatal("unexpected scene reset or asset change")
	}
}

func TestSceneResolution(t *testing.T) {
	g := &Gui{}
	v := NewMeshView(&Model{Parts: []*MeshPart{{Positions: []float32{0, 0, 0}}}})
	v.style.grid = false
	v.style.background = 0x123456
	for _, scale := range []int{50, 75, 0, 200} {
		p := v.style
		p.scale = scale
		v.setPreview(p)
		pix := g.scenePixels(v, 111, 67)
		if len(pix) != 111*67 || pix[0] != 0x123456 || pix[len(pix)-1] != 0x123456 {
			t.Fatalf("invalid output at scale %d", scale)
		}
	}
	if w, h := renderSize(1920, 1080, 200); w != 1920 || h != 1080 {
		t.Fatal("supersampling limit ignored")
	}
}

func TestSceneMaterial(t *testing.T) {
	v := &MeshView{style: defaultPreview()}
	m := sceneMaterial{}
	tri := [3]corner{{n: vec3{0, 0, 1}, tan: vec3{1, 0, 0}, sign: 1}}
	pixel := func() uint32 {
		return m.pixel(v, &tri, [3]float32{1}, nil, 0, 0, 0)
	}
	base := pixel()
	im := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	copy(im.Pix, []byte{255, 128, 128, 255})
	m.normal = newMipTexture(im)
	if pixel() == base {
		t.Fatal("normal map did not affect the material")
	}
	m.mask = m.normal
	if pixel() != 0xd7f5ff {
		t.Fatal("full glow mask did not override lighting")
	}
	bg := snapshotScene(im, "frame")
	im.Pix[0] = 0
	if bg.im.Pix[0] != 255 {
		t.Fatal("film buffer was reused by backdrop")
	}
}
