// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"image"
	"math"
	"path/filepath"
	"strconv"
	"strings"
)

type linkRow struct {
	head string // A title, or
	o    *Object
	name string
	kind string
}

type propRow struct{ i, depth int }

// panel shows one object.
type panel struct {
	g      *Gui
	p      *Package
	o      *Object
	tabs   []string
	tab    string
	err    string
	copies int
	links  []linkRow

	pic              *Object // The texture that is shown.
	tex              *TexInfo
	im, view         *image.NRGBA
	surf, mip, chan_ int
	zoom, ox, oy     float64
	grab             [2]int

	mesh *MeshView

	ed   *Editor
	path string
	crlf bool
	find string

	props  []Prop
	rows   []propRow
	shut   map[int]bool
	groups map[int]bool
	search string
	count  int

	raw []byte
}

const (
	tabPreview = "Preview"
	tabProps   = "Properties"
	tabRaw     = "Raw"
)

func (g *Gui) openPanel(p *Package, o *Object, tab string) {
	q := &panel{g: g, p: p, o: o, copies: g.app.copies(p, o)}
	g.finishEdit(true)
	if g.focus != "" && !strings.HasPrefix(g.focus, "assets") && g.focus != "objects" {
		g.focus = ""
	}
	q.loadLinks()
	k := o.Kind()
	if hasProps(k) {
		q.tabs = append(q.tabs, tabProps)
	}
	switch k {
	case kTexture:
		q.pic = o
	case kMaterial:
		q.pic = p.diffuse(o, nil)
	}
	if q.pic != nil || k == kModel || k == kMesh || k == kScript {
		q.tabs = append(q.tabs, tabPreview)
	}
	q.tabs = append(q.tabs, fmt.Sprintf("Links (%d)", max(0, len(q.links)-2)), tabRaw)
	q.tab = q.tabs[0]
	if len(q.tabs) == 2 {
		q.tab = tabRaw
	}
	for _, t := range q.tabs {
		if t == tab {
			q.tab = t
		}
	}
	g.panel = q
	q.load()
}

func (q *panel) loadLinks() {
	row := func(x *Object) linkRow { return linkRow{o: x, name: x.Name, kind: x.KindName()} }
	q.links = append(q.links, linkRow{head: "This object uses"})
	for _, id := range q.p.Links(q.o) {
		if x := q.p.ByID[id]; x != nil {
			q.links = append(q.links, row(x))
		} else {
			q.links = append(q.links, linkRow{name: q.p.NameOf(id), kind: "In another package"})
		}
	}
	q.links = append(q.links, linkRow{head: "Used by"})
	for _, x := range q.p.Objects {
		if len(q.links) > 1000 {
			break
		}
		for _, id := range q.p.Links(x) {
			if id == q.o.ID {
				q.links = append(q.links, row(x))
				break
			}
		}
	}
}

// load reads what the open tab shows.
func (q *panel) load() {
	a := q.g.app
	q.err = ""
	fail := func(err error) {
		if err != nil {
			q.err = sentence(err.Error())
		}
	}
	switch {
	case q.tab == tabProps:
		l, err := a.Props(q.p, q.o)
		fail(err)
		q.setProps(l)
	case q.tab == tabRaw:
		b, err := a.read(q.p)(q.o)
		fail(err)
		q.raw = b
	case q.tab == tabPreview && q.pic != nil:
		t, err := a.TexInfo(q.p, q.pic)
		if err != nil {
			fail(err)
			return
		}
		if q.tex == nil {
			q.surf = len(t.Surfaces) - 1
			if q.p.surface(q.pic, q.surf) == nil {
				q.surf = 0
			}
			if t.Surfaces[0].Format == 2 {
				q.chan_ = 5
			}
		}
		q.tex = t
		q.surf = min(q.surf, len(t.Surfaces)-1)
		q.mip = min(q.mip, t.Surfaces[q.surf].Mips-1)
		q.im, err = a.Picture(q.p, q.pic, q.surf, q.mip)
		fail(err)
		q.channel()
	case q.tab == tabPreview && q.o.Kind() == kScript:
		t, path, err := a.Script(q.p, q.o)
		fail(err)
		q.ed, q.path, q.crlf = NewEditor(t), path, strings.Contains(t, "\r\n")
	case q.tab == tabPreview:
		m, err := a.Model(q.p, q.o)
		if err != nil {
			fail(err)
			return
		}
		old := q.mesh
		q.mesh = NewMeshView(m)
		if old != nil && len(old.off) == len(q.mesh.off) {
			v := q.mesh
			v.yaw, v.pitch, v.dist, v.mid, v.mode, v.off = old.yaw, old.pitch, old.dist, old.mid, old.mode, old.off
		}
		for _, p := range m.Parts {
			if p.Texture >= 0 && q.mesh.tex[p.Texture] == nil {
				if im, err := a.Picture(q.p, q.p.Objects[p.Texture], -1, 0); err == nil {
					q.mesh.tex[p.Texture] = newMipTexture(im)
				}
			}
		}
	}
}

func (q *panel) draw(r Rect) {
	g, th, a := q.g, &q.g.th, q.g.app
	edited := a.edited(q.p, q.o)
	t := r.Top(g.n(32), g.n(4))
	g.rim(t, 6, th.Line2)
	if g.button(t.Right(g.n(70), -1), "revert", "Revert", look{off: !edited, tip: "Put the original back"}) {
		g.after = append(g.after, func() {
			g.fail(a.Revert(q.p, q.o))
			q.ed = nil
			q.load()
		})
	}
	if q.copies > 0 {
		s := fmt.Sprintf("Copies (%d)", q.copies)
		if g.button(t.Right(g.width(s)+g.n(20), -1), "copies", s, look{off: !edited,
			tip: fmt.Sprintf("Make the same change to the copies of this object in %d other package(s)", q.copies)}) {
			g.after = append(g.after, func() {
				note := ""
				g.run("Changing the copies", func(func(string)) (err error) { note, err = a.Spread(q.p, q.o); return }, func() {
					if note != "" {
						g.say(note, "")
					}
				})
			})
		}
	}
	f := exportFormats(q.o.Kind())
	var names []string
	for _, x := range f {
		names = append(names, x[1])
	}
	if i := g.choose(t.Right(g.n(90), -1), "export", "Export", names); i >= 0 {
		g.after = append(g.after, func() {
			path := ""
			g.run("Exporting "+q.o.Name, func(func(string)) (err error) { path, err = a.Export(q.p, q.o, f[i][0]); return }, func() {
				if path != "" {
					g.say("Saved "+path, path)
				}
			})
		})
	}
	if g.button(t.Right(g.n(70), 0), "import", "Import", look{tip: "Replace this object only"}) {
		g.after = append(g.after, q.askFile)
	}
	t = t.Pad(g.n(8), 0)
	size := q.o.Size
	if e := a.edit(q.p.Name, q.o.Index); e != nil {
		size = int64(e.Size)
	}
	s := q.o.KindName() + ", " + sizeText(size)
	if edited {
		s += ", edited"
	}
	g.labelIn(g.sans, t.Right(int(g.sans.Width(s, g.size(12)))+1, g.n(10)), s, th.Dim, right, 12)
	g.tooltip(t, q.o.Name)
	g.labelIn(g.sans, t, q.o.Name, th.Text, left, 14)

	now := 0
	for i, x := range q.tabs {
		if x == q.tab {
			now = i
		}
	}
	if i := g.UI.tabs(r.Top(g.n(30), g.n(8)), "object", q.tabs, now); i != now {
		g.after = append(g.after, func() { g.leave(func() { q.ed = nil; q.tab = q.tabs[i]; q.load() }) })
	}
	switch {
	case strings.HasPrefix(q.tab, "Links"):
		q.drawLinks(r)
	case q.err != "":
		g.empty(r, q.err)
	case q.tab == tabProps:
		q.drawProps(r)
	case q.tab == tabRaw:
		q.drawRaw(r)
	case q.pic != nil:
		q.drawTexture(r)
	case q.o.Kind() == kScript:
		q.drawScript(r)
	case q.mesh != nil:
		q.drawMesh(r)
	}
}

// ---- Import -------------------------------------------------------------------------------------

func (q *panel) askFile() {
	pat := "*.*"
	switch q.o.Kind() {
	case kTexture:
		pat = "*.png;*.jpg;*.jpeg;*.dds"
	case kModel, kMesh:
		pat = "*.obj"
	case kScript:
		pat = "*.lua;*.txt"
	}
	if l := q.g.pf.PickFiles("Import into "+q.o.Name, pat, false); len(l) > 0 {
		q.bring(l[0])
	}
}

func (q *panel) bring(file string) {
	g, a := q.g, q.g.app
	note := ""
	done := func() {
		if note != "" {
			g.say(note, "")
			q.ed = nil
			q.load()
		}
	}
	switch q.o.Kind() {
	case kTexture:
		var src *texSource
		g.run("Reading "+filepath.Base(file), func(func(string)) error {
			b, err := readSmall(file)
			if err != nil {
				return err
			}
			src, err = readPicture(b)
			return err
		}, func() {
			if src == nil {
				return
			}
			put := func(own bool) {
				g.run("Making the texture", func(func(string)) (err error) { note, err = a.ImportTexture(q.p, q.o, src, own); return }, done)
			}
			t, err := a.TexInfo(q.p, q.o)
			if err != nil {
				g.fail(err)
				return
			}
			s, W, H := t.Surfaces[len(t.Surfaces)-1], src.im.Rect.Dx(), src.im.Rect.Dy()
			if len(t.Surfaces) > 1 || s.W == W && s.H == H {
				put(false)
				return
			}
			text := fmt.Sprintf("The texture is %d x %d and the picture is %d x %d. Keeping the size of the texture is the safe choice, as larger ones need more memory in the game.", s.W, s.H, W, H)
			g.show(&dialog{title: "This picture has another size", w: g.n(560), h: g.n(170), draw: func(r Rect) {
				g.buttons(&r, "Cancel", g.closeDialog, "Use the size of the picture", func() { g.closeDialog(); put(true) },
					fmt.Sprintf("*Resize to %d x %d", s.W, s.H), func() { g.closeDialog(); put(false) })
				g.para(r, text, g.th.Text)
			}})
		})
	case kModel, kMesh:
		g.run("Making the model", func(func(string)) error {
			b, err := readSmall(file)
			if err != nil {
				return err
			}
			note, err = a.ImportModel(q.p, q.o, b)
			return err
		}, done)
	default:
		b, err := readSmall(file)
		if err == nil && len(b) == 0 {
			err = errors.New("the file is empty")
		}
		if err == nil {
			if q.o.Kind() == kScript {
				err = a.SetScript(q.p, q.o, string(b))
			} else {
				err = a.ImportRaw(q.p, q.o, b)
			}
		}
		if err != nil {
			g.fail(err)
			return
		}
		note = "Replaced by " + filepath.Base(file)
		done()
	}
}

// ---- Links ---------------------------------------------------------------------------------------

func (q *panel) drawLinks(r Rect) {
	g, th := q.g, &q.g.th
	if i, _ := g.list(r, "links", len(q.links), g.n(23), -1, func(i int, r Rect) {
		x := q.links[i]
		in := r.Pad(g.n(8), 0)
		if x.head != "" {
			g.Fill(r, th.Panel2)
			g.label(in, x.head, th.Dim, left)
			return
		}
		g.label(in.Right(min(g.n(160), in.W/3), g.n(8)), x.kind, th.Dim, left)
		c := th.Text
		if x.o != nil {
			c = th.Accent
		}
		n := x.name
		if n == "" {
			n = "(no name)"
		}
		g.label(in, n, c, left)
	}); i >= 0 && q.links[i].o != nil {
		o := q.links[i].o
		g.after = append(g.after, func() { g.jump(q.p, o) })
	}
}

// ---- Textures ----------------------------------------------------------------------------------------

func hasAlpha(f int) bool { return f == 1 || f == 2 || f == 3 || f == 14 || f == 18 }

// channel makes the picture for the channels that are chosen.
func (q *panel) channel() {
	q.view = nil
	if q.im == nil {
		return
	}
	v := image.NewNRGBA(q.im.Rect)
	s, d := q.im.Pix, v.Pix
	for i := 0; i+3 < len(s); i += 4 {
		switch q.chan_ {
		case 0:
			d[i], d[i+1], d[i+2], d[i+3] = s[i], s[i+1], s[i+2], 255
		case 1:
			copy(d[i:i+4], s[i:i+4])
		default:
			c := s[i+q.chan_-2]
			d[i], d[i+1], d[i+2], d[i+3] = c, c, c, 255
		}
	}
	q.view = v
}

func (q *panel) drawTexture(r Rect) {
	g, th := q.g, &q.g.th
	if q.tex == nil || q.view == nil {
		return
	}
	s := q.tex.Surfaces[q.surf]
	row := r.Top(g.n(28), g.n(8))
	names, ids := []string{"RGB", "R", "G", "B"}, []int{0, 2, 3, 4}
	if hasAlpha(s.Format) {
		names, ids = []string{"RGB", "With alpha", "R", "G", "B", "Alpha"}, []int{0, 1, 2, 3, 4, 5}
	}
	now := 0
	for i, c := range ids {
		if c == q.chan_ {
			now = i
		}
	}
	i, w := g.seg(row, "channel", names, now)
	row.Left(w, g.n(8))
	if ids[i] != q.chan_ {
		q.chan_ = ids[i]
		q.channel()
	}
	if len(q.tex.Surfaces) > 1 {
		i, w := g.seg(row, "surface", []string{"Small version", "Full size"}, q.surf)
		row.Left(w, g.n(8))
		if i != q.surf {
			g.after = append(g.after, func() { q.surf, q.mip = i, 0; q.load() })
		}
	}
	var sizes []string
	for m := 0; m < s.Mips; m++ {
		sizes = append(sizes, fmt.Sprintf("%d x %d", max(1, s.W>>m), max(1, s.H>>m)))
	}
	if i := g.choose(row.Left(g.n(120), g.n(10)), "mip", sizes[q.mip], sizes); i >= 0 {
		g.after = append(g.after, func() { q.mip = i; q.load() })
	}
	g.label(row, fmt.Sprintf("%s, %d x %d, %d size(s)", s.Name, s.W, s.H, s.Mips), th.Dim, left)

	if th.Light {
		g.Checks(r, g.n(10), 0xdddddd, 0xf6f6f6)
	} else {
		g.Checks(r, g.n(10), 0x2a2a2a, 0x1a1a1a)
	}
	W, H := float64(q.view.Rect.Dx()), float64(q.view.Rect.Dy())
	z := q.zoom
	if z == 0 {
		z = min(float64(r.W)/W, float64(r.H)/H, 8)
	}
	hover, held, _ := g.press("picture", r)
	mx, my := float64(g.in.X-r.X)-float64(r.W)/2, float64(g.in.Y-r.Y)-float64(r.H)/2
	if hover && g.in.Wheel != 0 {
		n := max(.05, min(64, z*math.Exp(g.in.Wheel*.18)))
		q.ox, q.oy = mx-(mx-q.ox)*n/z, my-(my-q.oy)*n/z
		q.zoom, z = n, n
		g.in.Wheel = 0
	}
	if held && g.in.Down {
		q.grab = [2]int{g.in.X, g.in.Y}
		if g.in.Double {
			q.zoom, q.ox, q.oy = 0, 0, 0
		}
	} else if held {
		q.ox += float64(g.in.X - q.grab[0])
		q.oy += float64(g.in.Y - q.grab[1])
		q.grab = [2]int{g.in.X, g.in.Y}
	}
	un := g.Clip(r)
	g.Image(q.view, float64(r.X)+(float64(r.W)-W*z)/2+q.ox, float64(r.Y)+(float64(r.H)-H*z)/2+q.oy, z)
	un()
	g.hint(r, "Wheel to zoom, drag to move, double click to fit")
}

func (g *Gui) hint(r Rect, s string) {
	if r.W < g.n(24) || r.H < g.n(36) {
		return
	}
	w := min(r.W-g.n(16), int(g.sans.Width(s, g.size(11)))+g.n(12))
	b := Rect{r.X + r.W - w - g.n(8), r.Y + r.H - g.n(28), w, g.n(20)}
	g.rounded(b, g.n(6), g.th.Panel, .7, false, false)
	g.labelIn(g.sans, b, s, g.th.Dim, center, 11)
	g.rounded(r, g.n(10), g.th.Panel, 1, false, true)
	g.rim(r, 10, g.th.Line)
}

// ---- Models ----------------------------------------------------------------------------------------------

func (q *panel) drawMesh(r Rect) {
	g, th, v := q.g, &q.g.th, q.mesh
	row := r.Top(g.n(28), g.n(8))
	i, w := g.seg(row, "mode", []string{"Textured", "Solid", "With edges", "Edges"}, v.mode)
	row.Left(w, g.n(12))
	if i != v.mode {
		v.mode, v.fresh = i, false
	}
	if n := len(v.m.Bones); n > 0 {
		s := fmt.Sprintf("Bones (%d)", n)
		if on, hit := g.check(row.Left(g.width(s)+g.n(24), g.n(12)), "bones", s, g.app.cfg.ShowBones); hit {
			g.app.cfg.ShowBones = on
			g.prefsDirty = true
		}
		if v.bones != g.app.cfg.ShowBones {
			v.bones, v.fresh = g.app.cfg.ShowBones, false
		}
	}
	verts, tris := 0, 0
	for _, p := range v.m.Parts {
		verts += len(p.Positions) / 3
		tris += len(p.Tris) / 3
	}
	g.label(row, fmt.Sprintf("%d vertices, %d triangles", verts, tris), th.Dim, left)

	// Initialize once on the first visible mesh, even with Scene collapsed.
	if !g.mute && g.renderer == nil && openMeshRenderer != nil && !g.app.cfg.SoftwarePreview && !g.gpuFailed {
		g.startGPU(v)
	}
	g.previewControls(&r)
	if g.sceneOpen {
		g.sceneControls(&r)
		g.rendererControls(&r, v, q.p)
	}
	v.setPreview(g.viewport)
	if !g.sceneOpen && g.renderer != nil && g.gameValues && !g.mute {
		v.loadGPUValues(g.app, q.p)
	}
	if v.style.metal && v.materials == nil && !g.mute {
		v.loadMaterials(g.app, q.p)
	}
	if bg := g.scenery; bg != nil && bg.world != nil && bg.world.overview {
		if bg.mode != v.mode {
			bg.mode, bg.fresh = v.mode, false
		}
		v = bg
		v.setPreview(g.viewport)
	}
	if v.world == nil && len(v.m.Parts) > 1 {
		h := g.n(22)
		wide := 0
		for _, p := range v.m.Parts {
			wide = max(wide, g.width(p.Name))
		}
		b := Rect{r.X + g.n(8), r.Y + g.n(8), min(wide+g.n(52), r.W*46/100), min(h*len(v.m.Parts)+g.n(10), r.H-g.n(16))}
		defer func() {
			// It lies on the picture, so it is drawn last but takes its clicks first.
			if g.mute {
				return
			}
			q.parts(b, h)
		}()
		if g.mute {
			q.parts(b, h)
		}
	}
	hover, held, _ := g.press("model", r)
	if g.in.Right && g.in.Down && hover {
		g.active, held = "model", true
	}
	if held && g.in.Down {
		if g.mute && g.in.Ctrl && !g.in.Right && v.world != nil && r.W > 0 && r.H > 0 {
			g.active = ""
			g.placeWorld(q.mesh, v, (float64(g.in.X-r.X)+.5)/float64(r.W), (float64(g.in.Y-r.Y)+.5)/float64(r.H), true)
			return
		}
		q.grab = [2]int{g.in.X, g.in.Y}
		if g.in.Double {
			v.Fit()
			if v.world != nil {
				v.world.resetCamera(v)
			}
		}
	} else if dx, dy := float64(g.in.X-q.grab[0]), float64(g.in.Y-q.grab[1]); held && (dx != 0 || dy != 0) {
		q.grab = [2]int{g.in.X, g.in.Y}
		if g.in.Right || g.in.Shift {
			vh := float64(max(1, v.h)) / float64(max(1, r.H))
			v.Move(dx*vh, dy*vh)
		} else {
			v.Turn(dx, dy)
		}
	}
	if hover && g.in.Wheel != 0 {
		f := math.Exp(-g.in.Wheel * .12)
		if picker, ok := g.renderer.(mapPicker); v.world != nil && ok && r.W > 0 && r.H > 0 {
			u, t := (float64(g.in.X-r.X)+.5)/float64(r.W), (float64(g.in.Y-r.Y)+.5)/float64(r.H)
			hit, found := picker.pickMap(v, u, t)
			v.zoomMap(f, hit, found)
		} else {
			v.Zoom(f)
		}
		g.in.Wheel = 0
	}
	if !g.mute && r.W > 0 && r.H > 0 {
		pix := g.scenePixels(v, r.W, r.H)
		c := r.And(g.clip)
		for y := c.Y; y < c.Y+c.H; y++ {
			copy(g.Pix[y*g.Canvas.W+c.X:y*g.Canvas.W+c.X+c.W], pix[(y-r.Y)*r.W+c.X-r.X:])
		}
	}
	if v.world != nil {
		g.drawMapMarker(r, v)
		g.hint(r, "Ctrl-click to place, right drag to pan, wheel to zoom at cursor, double click to fit")
	} else {
		g.hint(r, "Drag to turn, right drag to move, wheel to zoom, double click to fit")
	}
}

func (q *panel) parts(b Rect, h int) {
	g, v := q.g, q.mesh
	g.rounded(b, g.n(7), g.th.Panel, .85, false, false)
	g.area(b.Inset(g.n(5)), "parts", func(r Rect) int {
		for i, p := range v.m.Parts {
			if on, hit := g.check(r.Top(h, 0), "part/"+itoa(i), p.Name, !v.off[i]); hit {
				v.off[i], v.fresh = !on, false
			}
			r.H = h * len(v.m.Parts)
		}
		return h * len(v.m.Parts)
	})
	if g.over(b) && g.in.Wheel != 0 {
		g.in.Wheel = 0
	}
	if g.over(b) && g.in.Down && g.active == "" {
		g.active = "parts"
	}
}

// ---- Scripts -------------------------------------------------------------------------------------------------

func (q *panel) saveScript() bool {
	t := q.ed.Text()
	if q.crlf {
		t = strings.ReplaceAll(t, "\n", "\r\n")
	}
	if err := q.g.app.SetScript(q.p, q.o, t); err != nil {
		q.g.fail(err)
		return false
	}
	q.ed.saved = len(q.ed.undo)
	q.ed.typing = false
	q.g.say("Script saved", "")
	return true
}

func (q *panel) drawScript(r Rect) {
	g := q.g
	if q.ed == nil {
		return
	}
	row := r.Top(g.n(28), g.n(8))
	if g.button(row.Right(g.n(100), g.n(8)), "save script", "Save script", look{main: true, off: !q.ed.Changed()}) {
		g.after = append(g.after, func() { q.saveScript() })
	}
	if _, enter := g.input(row.Right(g.n(200), g.n(8)), "find text", &q.find, field{hint: "Find, then Enter"}); enter {
		if q.ed.Find(q.find) {
			q.ed.sy = float64(max(0, q.ed.caret.line*g.n(18)-r.H/2))
		} else if q.find != "" {
			g.say("Not found", "")
		}
		g.in.Key = KeyNone
	}
	g.label(row, q.path, g.th.Dim, left)
	if g.editor(r, "script", q.ed) && q.ed.Changed() {
		g.after = append(g.after, func() { q.saveScript() })
	}
}

// ---- Raw data -----------------------------------------------------------------------------------------------------

func shortFloat(f float64, digits int) string {
	return strconv.FormatFloat(f, 'g', digits, 64)
}

func (q *panel) drawRaw(r Rect) {
	g, th, b := q.g, &q.g.th, q.raw
	g.label(r.Top(g.n(22), g.n(4)), sizeText(int64(len(b)))+". Numbers are big endian. Click one to change it.", th.Dim, left)
	size := g.size(12)
	cw := g.mono.step('0', size)
	put := func(r Rect, x float64, s string, c Color) {
		if !g.mute {
			g.Text(g.mono, s, float64(r.X)+x*cw, g.baseline(g.mono, r, size), size, c)
		}
	}
	g.list(r, "raw", (len(b)+15)/16, g.n(21), -1, func(i int, r Rect) {
		r = r.Pad(g.n(6), 0)
		at := i * 16
		put(r, 0, fmt.Sprintf("%06x", at), th.Dim)
		row := b[at:min(at+16, len(b))]
		text := ""
		for _, c := range row {
			if c > 31 && c < 127 {
				text += string(rune(c))
			} else {
				text += "."
			}
		}
		for k := 0; k+4 <= len(row); k += 4 {
			v := be.Uint32(row[k:])
			x := 8 + float64(k/4)*9
			w := Rect{r.X + int((x-.3)*cw), r.Y + 1, int(8.6 * cw), r.H - 2}
			hover, _, ok := g.press("word/"+itoa(at+k), w)
			if hover {
				g.Fill(w, th.Sel)
			}
			f := float64(math.Float32frombits(v))
			if !g.mute && g.over(w) {
				g.tooltip(w, fmt.Sprintf("0x%X\nFloat %s\nWhole number %d\nClick to change", at+k, shortFloat(f, 7), int32(v)))
			}
			if ok {
				g.after = append(g.after, func() { q.askWord(at + k) })
			}
			put(r, x, fmt.Sprintf("%08x", v), th.Text)
			s := "\u00b7"
			if f == 0 {
				s = "0"
			} else if m := math.Abs(f); m > 1e-5 && m < 1e7 {
				s = shortFloat(f, 5)
			}
			put(r, 45+float64(k/4)*10+float64(10-len([]rune(s))), s, th.Dim)
		}
		put(r, 87, text, th.Text)
	})
}

func (q *panel) askWord(at int) {
	g := q.g
	v := be.Uint32(q.raw[at:])
	kinds := []string{"Float", "Whole number", "Hex"}
	kind := 0
	show := func() string {
		switch kind {
		case 0:
			return shortFloat(float64(math.Float32frombits(v)), 8)
		case 1:
			return strconv.Itoa(int(int32(v)))
		}
		return fmt.Sprintf("%08x", v)
	}
	text := show()
	ok := func() {
		s := strings.TrimSpace(text)
		var n uint32
		var err error
		switch kind {
		case 0:
			var f float64
			f, err = strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 32)
			n = math.Float32bits(float32(f))
		case 1:
			var x int64
			x, err = strconv.ParseInt(s, 10, 64)
			if x < math.MinInt32 || x > math.MaxUint32 {
				err = errors.New("range")
			}
			n = uint32(x)
		default:
			var x uint64
			x, err = strconv.ParseUint(strings.TrimPrefix(strings.ToLower(s), "0x"), 16, 32)
			n = uint32(x)
		}
		if err != nil {
			g.fail(errors.New("this is not a number"))
			return
		}
		g.closeDialog()
		g.fail(g.app.SetWord(q.p, q.o, at, n))
		q.load()
	}
	g.show(&dialog{title: fmt.Sprintf("Value at 0x%X", at), w: g.n(420), h: g.n(140), draw: func(r Rect) {
		g.buttons(&r, "Cancel", g.closeDialog, "*Change", ok)
		row := r.Top(g.n(28), 0)
		if i := g.choose(row.Left(g.n(130), g.n(8)), "word kind", kinds[kind], kinds); i >= 0 {
			kind = i
			text = show()
			g.focus, g.ed = "word value", editState{}
		}
		if _, enter := g.input(row, "word value", &text, field{}); enter {
			g.in.Key = KeyNone
			g.after = append(g.after, ok)
		}
	}})
	g.focus = "word value"
}

// ---- Properties -------------------------------------------------------------------------------------------------------

func propText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float32:
		return shortFloat(float64(x), 7)
	case []float32:
		s := make([]string, len(x))
		for i, f := range x {
			s[i] = shortFloat(float64(f), 7)
		}
		return strings.Join(s, " ")
	}
	return fmt.Sprint(v)
}

func (q *panel) setProps(l []Prop) {
	first := q.groups == nil
	q.props = l
	q.groups = map[int]bool{}
	q.count = 0
	for _, p := range l {
		if p.Parent >= 0 {
			q.groups[p.Parent] = true
		}
		if p.Key != "" {
			q.count++
		}
	}
	if first {
		q.shut = map[int]bool{}
		if len(l) > 400 {
			for i := range q.groups {
				if l[i].Parent >= 0 {
					q.shut[i] = true
				}
			}
		}
	}
	q.fillProps()
}

func (q *panel) fillProps() {
	q.rows = q.rows[:0:0]
	s := strings.ToLower(q.search)
	n := len(q.props)
	depth, show := make([]int, n), make([]bool, n)
	if s != "" {
		hit := make([]bool, n)
		for i, p := range q.props {
			hit[i] = strings.Contains(strings.ToLower(p.Name+" "+propText(p.Value)+" "+p.Note), s)
			// Everything below a match belongs to it, and everything above shows the way.
			if p.Parent >= 0 && hit[p.Parent] && strings.Contains(strings.ToLower(q.props[p.Parent].Name), s) {
				hit[i] = true
			}
			if hit[i] {
				for k := i; k >= 0 && !show[k]; k = q.props[k].Parent {
					show[k] = true
				}
			}
		}
	}
	kids := make(map[int][]int, len(q.groups)+1)
	for i, p := range q.props {
		if p.Parent >= 0 {
			depth[i] = depth[p.Parent] + 1
		}
		if s == "" || show[i] {
			kids[p.Parent] = append(kids[p.Parent], i)
		}
	}
	var walk func(at int)
	walk = func(at int) {
		for _, i := range kids[at] {
			q.rows = append(q.rows, propRow{i, depth[i]})
			if s != "" || !q.shut[i] {
				walk(i)
			}
		}
	}
	walk(-1)
}

func (q *panel) set(i int, v any) {
	l, err := q.g.app.SetProp(q.p, q.o, q.props[i].Key, v)
	if err != nil {
		q.g.fail(err)
		return
	}
	q.props = l
}

func number(s string) (float64, error) {
	f, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(s), ",", "."), 64)
	if err != nil {
		return 0, errors.New("this is not a number")
	}
	return f, nil
}

func (q *panel) drawProps(r Rect) {
	g, th := q.g, &q.g.th
	row := r.Top(g.n(28), g.n(8))
	s := itoa(q.count) + " values"
	g.label(row.Right(g.width(s), g.n(10)), s, th.Dim, right)
	if len(q.groups) > 1 {
		if g.button(row.Right(g.n(80), g.n(6)), "close all", "Close all", look{}) {
			for i := range q.groups {
				q.shut[i] = true
			}
			q.fillProps()
		}
		if g.button(row.Right(g.n(80), g.n(8)), "open all", "Open all", look{}) {
			q.shut = map[int]bool{}
			q.fillProps()
		}
	}
	if c, _ := g.input(row, "search props", &q.search, field{hint: "Search property or value"}); c {
		g.scroll["props"] = 0
		q.fillProps()
	}
	if i, click := g.list(r, "props", len(q.rows), g.n(25), -1, func(i int, r Rect) { q.drawProp(q.rows[i], r) }); click {
		if k := q.rows[i].i; q.groups[k] && q.props[k].Type == "group" && q.search == "" {
			q.shut[k] = !q.shut[k]
			q.fillProps()
		}
	}
}

func (q *panel) drawProp(x propRow, r Rect) {
	g, th := q.g, &q.g.th
	p := q.props[x.i]
	if p.Type == "group" {
		g.FillA(r, th.Panel2, .7)
	}
	in := r.Pad(g.n(4), 0)
	name := in.Left(in.W*42/100, g.n(8))
	name.Left(x.depth*g.n(14), 0)
	sign := name.Left(g.n(14), g.n(2))
	if q.groups[x.i] {
		t := "\u2212"
		if q.shut[x.i] && q.search == "" {
			t = "+"
		}
		g.label(sign, t, th.Dim, center)
	}
	g.label(name, p.Name, th.Text, left)
	if g.width(p.Name) > name.W {
		g.tooltip(name, p.Name)
	}
	if p.Type == "group" {
		g.labelIn(g.sans, in, p.Note, th.Dim, left, 12)
		return
	}
	if p.Type != "link" {
		g.labelIn(g.sans, in.Right(g.n(42), g.n(6)), p.Type, th.Dim, right, 11)
	}
	if p.Note != "" {
		w := min(int(g.sans.Width(p.Note, g.size(12)))+1, in.W*45/100)
		n := in.Right(w, g.n(8))
		g.labelIn(g.sans, n, p.Note, th.Dim, left, 12)
		g.tooltip(n, p.Note)
	}
	in = in.Pad(0, g.n(2))
	id := "prop/" + itoa(x.i)
	switch v := p.Value.(type) {
	case bool:
		if on, hit := g.check(in, id, "", v); hit {
			g.after = append(g.after, func() { q.set(x.i, on) })
		}
	case string:
		if p.Type == "link" {
			g.label(in, v, th.Text, left)
			return
		}
		g.input(in, id, &v, field{readonly: p.Key == "", commit: func(s string) { q.set(x.i, s) }})
	case []float32:
		n := len(v)
		from := 0
		if p.Type == "color" {
			c := in.Left(in.H, g.n(4))
			part := func(f float32) Color { return Color(max(0, min(255, int(f*255)))) }
			g.Fill(c, part(v[0])<<16|part(v[1])<<8|part(v[2]))
			g.Border(c, 1, th.Line2)
		}
		if p.Type == "matrix" {
			// The last row is the place, which is what matters most.
			if g.button(in.Right(g.n(40), g.n(4)), id+"/all", "All", look{tip: "All 16 numbers"}) {
				g.after = append(g.after, func() { q.askMatrix(x.i) })
			}
			from, n = 12, 3
			g.labelIn(g.sans, in.Right(g.n(48), g.n(4)), "position", th.Dim, left, 12)
		}
		for k := 0; k < n; k++ {
			a, b := in.W*k/n, in.W*(k+1)/n
			t := shortFloat(float64(v[from+k]), 7)
			g.input(Rect{in.X + a, in.Y, b - a - g.n(3), in.H}, id+"/"+itoa(k), &t, field{readonly: p.Key == "", commit: func(s string) {
				f, err := number(s)
				if err != nil {
					g.fail(err)
					return
				}
				l := make([]any, len(v))
				for j, y := range q.props[x.i].Value.([]float32) {
					l[j] = float64(y)
				}
				l[from+k] = f
				q.set(x.i, l)
			}})
		}
	default:
		t := propText(p.Value)
		g.input(in, id, &t, field{readonly: p.Key == "", commit: func(s string) {
			f, err := number(s)
			if err != nil {
				g.fail(err)
				return
			}
			q.set(x.i, f)
		}})
	}
}

func (q *panel) askMatrix(i int) {
	g := q.g
	v := q.props[i].Value.([]float32)
	text := make([]string, 16)
	for k := range text {
		text[k] = shortFloat(float64(v[k]), 7)
	}
	g.show(&dialog{title: q.props[i].Name, w: g.n(620), h: g.n(250), draw: func(r Rect) {
		g.buttons(&r, "Cancel", g.closeDialog, "*Change", func() {
			l := make([]any, 16)
			for k, s := range text {
				f, err := number(s)
				if err != nil {
					g.fail(err)
					return
				}
				l[k] = f
			}
			g.closeDialog()
			q.set(i, l)
		})
		for y := 0; y < 4; y++ {
			row := r.Top(g.n(28), g.n(6))
			for k := 0; k < 4; k++ {
				g.input(Rect{row.X + row.W*k/4, row.Y, row.W/4 - g.n(6), row.H}, fmt.Sprintf("matrix/%d", 4*y+k), &text[4*y+k], field{})
			}
		}
	}})
}

// previewControls shares the look across models, leaving the camera per model.
func (g *Gui) previewControls(r *Rect) {
	p := &g.viewport
	if p.light == 0 {
		*p = defaultPreview()
	}
	row := r.Top(g.n(28), g.n(8))
	controls := row
	if row.W < g.n(490) {
		controls = r.Top(g.n(28), g.n(6))
	} else {
		controls = row.Right(g.n(342), g.n(14))
	}
	if g.button(controls.Right(g.n(62), g.n(8)), "preview/reset", "Reset", look{tip: "Reset scene, lighting, resolution and grid. Keep the camera."}) {
		*p = defaultPreview()
		g.backdrop, g.scenery = nil, nil
		g.gameValues, g.matchLight, g.sceneAxis = false, false, 0
		if g.panel != nil && g.panel.mesh != nil {
			g.panel.mesh.fresh = false
		}
	}
	if g.button(controls.Left(g.n(70), g.n(8)), "preview/scene", "Scene", look{on: g.sceneOpen, tip: "Backdrop, render scale, materials and moving light"}) {
		g.sceneOpen = !g.sceneOpen
	}
	p.grid, _ = g.check(controls.Right(g.n(58), g.n(6)), "preview/grid", "Grid", p.grid)
	if g.button(controls, "preview/bg", "Background", look{left: true, tip: "Choose a preset or enter a hex color"}) {
		g.after = append(g.after, g.backgroundDialog)
	}
	swatch := controls.Right(g.n(28), 0).Inset(g.n(5))
	g.surface(swatch, 4, p.background)
	g.rim(swatch, 4, g.th.Dim)
	g.label(row.Left(g.n(36), g.n(6)), "Light", g.th.Text, left)
	value := row.Right(g.n(44), g.n(6))
	level := g.slider(row.Pad(g.n(3), 0), "preview/light", float64(p.light-50)/200)
	p.light = 50 + int(math.Round(level*200))
	g.label(value, fmt.Sprintf("%d%%", p.light), g.th.Accent, right)
	g.tooltip(row, "50% to 250%. Original lighting at 100%.")
}

func previewColor(text string) (Color, bool) {
	t := strings.TrimPrefix(strings.TrimSpace(text), "#")
	n, err := strconv.ParseUint(t, 16, 24)
	return Color(n), len(t) == 6 && err == nil
}

func (g *Gui) backgroundDialog() {
	text := fmt.Sprintf("#%06X", g.viewport.background)
	g.show(&dialog{title: "Viewport background", w: g.n(390), h: g.n(238), draw: func(r Rect) {
		row := r.Top(g.n(36), g.n(14))
		presets := [...]Color{0x000000, 0x12141a, 0x203449, 0x555963, 0x888888, 0xc8d0da, 0xf5f5f5}
		for i, c := range presets {
			label := fmt.Sprintf("#%06X", c)
			b := row.Left((row.W-g.n(8)*(len(presets)-1-i))/(len(presets)-i), g.n(8))
			if g.button(b, "preview/color/"+itoa(i), "", look{tip: label}) {
				text = label
				g.setFocus("")
			}
			g.surface(b.Inset(g.n(4)), 4, c)
		}
		line := r.Top(g.n(30), g.n(5))
		g.label(line.Left(g.n(70), g.n(8)), "Hex color", g.th.Text, left)
		chip := line.Right(g.n(42), g.n(8))
		_, enter := g.input(line, "preview/hex", &text, field{})
		col, valid := previewColor(text)
		var apply func()
		if valid {
			g.surface(chip, 5, col)
			g.rim(chip, 5, g.th.Line2)
			apply = func() {
				g.viewport.background = col
				g.backdrop = nil
				g.closeDialog()
			}
			if enter {
				g.after = append(g.after, apply)
			}
		} else {
			g.label(r.Top(g.n(22), 0), "Use six hex digits, for example #203449.", g.th.Bad, left)
		}
		g.buttons(&r, "Cancel", g.closeDialog, "*Apply", apply)
	}})
}
