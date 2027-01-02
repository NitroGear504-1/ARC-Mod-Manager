// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// The Windows message loop is locked to one OS thread. Use a separate hidden
// drawable so the main window keeps its GDI pixel format and DPI behavior.
var systemGL *syscall.LazyDLL

type glPreview struct {
	win, dc, rc uintptr
	dll         *syscall.LazyDLL
	fn          map[string]uintptr
	program     uintptr
	params      uintptr
	fbo         uintptr
	color       uintptr
	depth       uintptr
	width       int
	height      int
	pixels      []uint32
	models      map[*Model]*glModel
	mapView     *MeshView
	mapCamera   camera
	sun         sunCache
}

type glModel struct {
	parts    []glPart
	textures map[*mipTexture]uintptr
	mapped   bool
	detail   *mipTexture
}

type glPart struct {
	vao, vb, ib       uintptr
	instances, copies uintptr
	tiles             uintptr
	count, indexType  uintptr
	maps              [3]uintptr
	alpha             bool
}

const (
	glBuffer = 0x8892
	glIndices = 0x8893
	glTexture = 0x0de1
	glFrame = 0x8d40
	glRender = 0x8d41
)

func (d *glPreview) call(name string, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(d.fn[name], args...)
	return r
}

// The pointer is valid only for the synchronous call. GL copies all uploads.
func (d *glPreview) data(name string, p unsafe.Pointer, before ...uintptr) uintptr {
	var pin runtime.Pinner
	pin.Pin(p)
	defer pin.Unpin()
	return d.call(name, append(before, uintptr(p))...)
}

func (d *glPreview) create(kind string) uintptr {
	var id uint32
	d.data("Gen"+kind, unsafe.Pointer(&id), 1)
	return uintptr(id)
}

func (d *glPreview) drop(kind string, id uintptr) {
	if id == 0 {
		return
	}
	n := uint32(id)
	d.data("Delete"+kind, unsafe.Pointer(&n), 1)
}

func (d *glPreview) check(where string) error {
	if code := uint32(d.call("GetError")); code != 0 {
		return fmt.Errorf("OpenGL %s failed (0x%x), using CPU", where, code)
	}
	return nil
}

func openGLPreview() (meshRenderer, error) {
	d := &glPreview{fn: make(map[string]uintptr), models: make(map[*Model]*glModel)}
	ok := false
	defer func() {
		if !ok {
			d.close()
		}
	}()
	// Load the system driver, never a DLL from a mod or working directory.
	var path [1024]uint16
	n, _, _ := kernel32.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))
	if n == 0 || n >= uintptr(len(path)) {
		return nil, fmt.Errorf("cannot locate system OpenGL")
	}
	if systemGL == nil {
		systemGL = syscall.NewLazyDLL(filepath.Join(syscall.UTF16ToString(path[:n]), "opengl32.dll"))
	}
	d.dll = systemGL
	if err := d.dll.Load(); err != nil {
		return nil, err
	}
	d.win, _, _ = pCreateWindow.Call(0, uintptr(unsafe.Pointer(wide("STATIC"))), 0, 0x80000000, 0, 0, 1, 1, 0, 0, 0, 0)
	if d.win == 0 {
		return nil, fmt.Errorf("cannot create OpenGL drawable")
	}
	d.dc, _, _ = user32.NewProc("GetDC").Call(d.win)
	if d.dc == 0 {
		return nil, fmt.Errorf("cannot obtain OpenGL device context")
	}
	// PIXELFORMATDESCRIPTOR: draw to window, support OpenGL, RGBA.
	pfd := [40]byte{0: 40, 2: 1, 4: 0x24, 9: 32, 16: 8, 23: 24}
	id, _, _ := gdi32.NewProc("ChoosePixelFormat").Call(d.dc, uintptr(unsafe.Pointer(&pfd)))
	if id == 0 {
		return nil, fmt.Errorf("no OpenGL pixel format")
	}
	if set, _, _ := gdi32.NewProc("SetPixelFormat").Call(d.dc, id, uintptr(unsafe.Pointer(&pfd))); set == 0 {
		return nil, fmt.Errorf("cannot set OpenGL pixel format")
	}
	d.rc, _, _ = d.dll.NewProc("wglCreateContext").Call(d.dc)
	if d.rc == 0 {
		return nil, fmt.Errorf("cannot create OpenGL context")
	}
	if yes, _, _ := d.dll.NewProc("wglMakeCurrent").Call(d.dc, d.rc); yes == 0 {
		return nil, fmt.Errorf("cannot activate OpenGL")
	}
	get := d.dll.NewProc("wglGetProcAddress")
	for _, name := range strings.Fields(`
		GetError GetIntegerv GetString Enable Disable Clear Viewport ReadPixels DepthFunc PolygonMode BlendFunc
		GenFramebuffers DeleteFramebuffers BindFramebuffer CheckFramebufferStatus FramebufferRenderbuffer FramebufferTexture2D DrawBuffer ReadBuffer
		GenRenderbuffers BindRenderbuffer RenderbufferStorage
		CreateProgram AttachShader LinkProgram GetProgramiv GetProgramInfoLog UseProgram
		CreateShader ShaderSource CompileShader GetShaderiv GetShaderInfoLog DeleteShader
		GetUniformLocation Uniform4fv Uniform1i
		GenVertexArrays BindVertexArray DeleteVertexArrays GenBuffers BindBuffer DeleteBuffers BufferData
		EnableVertexAttribArray VertexAttribPointer DrawElements VertexAttribDivisor DrawElementsInstanced
		GenTextures BindTexture ActiveTexture DeleteTextures TexParameteri TexImage2D GenerateMipmap`) {
		proc := d.dll.NewProc("gl"+name)
		if proc.Find() == nil {
			d.fn[name] = proc.Addr()
			continue
		}
		b := append([]byte("gl"+name), 0)
		addr, _, _ := get.Call(uintptr(unsafe.Pointer(&b[0])))
		if addr <= 3 || addr == ^uintptr(0) {
			return nil, fmt.Errorf("OpenGL 3.3 unavailable (gl%s)", name)
		}
		d.fn[name] = addr
	}
	var major, minor int32
	d.data("GetIntegerv", unsafe.Pointer(&major), 0x821b)
	d.data("GetIntegerv", unsafe.Pointer(&minor), 0x821c)
	if major < 3 || major == 3 && minor < 3 {
		return nil, fmt.Errorf("OpenGL 3.3 required")
	}
	if err := d.link(); err != nil {
		return nil, err
	}
	d.fbo = d.create("Framebuffers")
	d.color, d.depth = d.create("Renderbuffers"), d.create("Renderbuffers")
	d.call("BindFramebuffer", glFrame, d.fbo)
	d.call("Enable", 0xb71) // depth test
	d.call("DepthFunc", 0x203) // less or equal
	d.call("Disable", 0xbd0) // no dithering
	d.call("BlendFunc", 0x302, 0x303)
	if err := d.check("initialization"); err != nil {
		return nil, err
	}
	ok = true
	return d, nil
}

// glGetString returns driver-owned, null-terminated ASCII for this context.
func (d *glPreview) description(key uintptr) string {
	address := d.call("GetString", key)
	if address == 0 {
		return "unknown"
	}
	var b strings.Builder
	for i := uintptr(0); i < 256; i++ {
		c := *(*byte)(memory(address + i))
		if c == 0 {
			break
		}
		b.WriteByte(c)
	}
	return b.String()
}

func (d *glPreview) close() {
	// The context is not shared. Destroying it releases all remaining GL objects.
	if d.rc != 0 {
		d.dll.NewProc("wglMakeCurrent").Call(0, 0)
		d.dll.NewProc("wglDeleteContext").Call(d.rc)
		d.rc = 0
	}
	if d.dc != 0 {
		user32.NewProc("ReleaseDC").Call(d.win, d.dc)
		d.dc = 0
	}
	if d.win != 0 {
		pDestroyWindow.Call(d.win)
		d.win = 0
	}
	// A closed preview must not keep model keys, images or map picks alive.
	*d = glPreview{}
}

func (d *glPreview) status(kind string, obj, flag uintptr) error {
	var ok int32
	d.data("Get"+kind+"iv", unsafe.Pointer(&ok), obj, flag)
	if ok == 0 {
		var buf [1024]byte
		d.data("Get"+kind+"InfoLog", unsafe.Pointer(&buf[0]), obj, uintptr(len(buf)), 0)
		return fmt.Errorf("OpenGL %s: %s", kind, strings.TrimRight(string(buf[:]), "\x00"))
	}
	return nil
}

func (d *glPreview) link() error {
	d.program = d.call("CreateProgram")
	for _, stage := range []struct {
		kind uintptr
		src  string
	}{{0x8b31, arcVertex}, {0x8b30, arcFragment}} {
		shader := d.call("CreateShader", stage.kind)
		src := append([]byte(stage.src), 0)
		var pin runtime.Pinner
		pin.Pin(&src[0])
		ptr := uintptr(unsafe.Pointer(&src[0]))
		pin.Pin(&ptr)
		d.call("ShaderSource", shader, 1, uintptr(unsafe.Pointer(&ptr)), 0)
		pin.Unpin()
		d.call("CompileShader", shader)
		if err := d.status("Shader", shader, 0x8b81); err != nil {
			return err
		}
		d.call("AttachShader", d.program, shader)
		d.call("DeleteShader", shader)
	}
	d.call("LinkProgram", d.program)
	if err := d.status("Program", d.program, 0x8b82); err != nil {
		return err
	}
	d.call("UseProgram", d.program)
	for i, name := range []string{"baseMap", "normalMap", "maskMap", "sunDepth", "params[0]"} {
		b := append([]byte(name), 0)
		loc := d.data("GetUniformLocation", unsafe.Pointer(&b[0]), d.program)
		if int32(loc) < 0 {
			return fmt.Errorf("missing shader input %s", name)
		}
		if i == 4 {
			d.params = loc
		} else {
			d.call("Uniform1i", loc, uintptr(i))
		}
	}
	return nil
}

func (d *glPreview) resize(w, h int) error {
	if w == d.width && h == d.height {
		return nil
	}
	// Both renderbuffers are mutated in place. On failure even the previous
	// dimensions must force a fresh allocation on retry.
	d.width, d.height, d.pixels = 0, 0, nil
	for _, a := range [][3]uintptr{{d.color, 0x8058, 0x8ce0}, {d.depth, 0x81a6, 0x8d00}} {
		d.call("BindRenderbuffer", glRender, a[0])
		d.call("RenderbufferStorage", glRender, a[1], uintptr(w), uintptr(h))
		d.call("FramebufferRenderbuffer", glFrame, a[2], glRender, a[0])
	}
	if uint32(d.call("CheckFramebufferStatus", glFrame)) != 0x8cd5 {
		return fmt.Errorf("incomplete OpenGL framebuffer, using CPU")
	}
	d.call("Viewport", 0, 0, uintptr(w), uintptr(h))
	if err := d.check("resize"); err != nil {
		return err
	}
	d.width, d.height, d.pixels = w, h, make([]uint32, w*h)
	return nil
}

func (d *glPreview) texture(m *glModel, t *mipTexture) uintptr {
	return d.uploadTexture(m, t, true)
}

func (d *glPreview) uploadTexture(m *glModel, t *mipTexture, mipmaps bool) uintptr {
	if t == nil {
		return 0
	}
	if id := m.textures[t]; id != 0 {
		return id
	}
	im := t.levels[0]
	id := d.create("Textures")
	d.call("BindTexture", glTexture, id)
	filter := uintptr(0x2601) // GL_LINEAR for the level-zero-only light atlas.
	if mipmaps {
		filter = 0x2703
	}
	d.call("TexParameteri", glTexture, 0x2801, filter)
	d.call("TexParameteri", glTexture, 0x2800, 0x2601)
	d.data("TexImage2D", unsafe.Pointer(&im.Pix[0]), glTexture, 0, 0x8058,
		uintptr(im.Rect.Dx()), uintptr(im.Rect.Dy()), 0, 0x1908, 0x1401)
	if mipmaps {
		d.call("GenerateMipmap", glTexture)
	}
	m.textures[t] = id
	return id
}

func (d *glPreview) upload(target uintptr, size int, ptr unsafe.Pointer) uintptr {
	id := d.create("Buffers")
	d.call("BindBuffer", target, id)
	var pin runtime.Pinner
	pin.Pin(ptr)
	d.call("BufferData", target, uintptr(size), uintptr(ptr), 0x88e4)
	pin.Unpin()
	return id
}

func (d *glPreview) release(m *glModel) {
	for _, p := range m.parts {
		d.drop("VertexArrays", p.vao)
		d.drop("Buffers", p.vb)
		d.drop("Buffers", p.ib)
		if p.instances != 0 {
			d.drop("Buffers", p.instances)
		}
		if p.tiles != 0 {
			d.drop("Buffers", p.tiles)
		}
	}
	for _, id := range m.textures {
		d.drop("Textures", id)
	}
}

func (d *glPreview) model(v *MeshView) (*glModel, error) {
	if m := d.models[v.m]; m != nil {
		if m.mapped || v.materials == nil {
			return m, nil
		}
		delete(d.models, v.m)
		d.release(m)
	}
	m := &glModel{textures: make(map[*mipTexture]uintptr), mapped: v.materials != nil, parts: make([]glPart, len(v.m.Parts))}
	// Commit only after every part succeeds. A late invalid index or a GL
	// allocation error must not leave a half-built model on the next draw.
	ready := false
	defer func() {
		if !ready {
			d.release(m)
		}
	}()
	for i, p := range v.m.Parts {
		if len(p.Tris) == 0 {
			continue
		}
		for _, index := range p.Tris {
			if uint64(index) >= uint64(len(p.Positions)/3) {
				return nil, fmt.Errorf("invalid index in %s", p.Name)
			}
		}
		part := &m.parts[i]
		var mat *sceneMaterial
		if i < len(v.materials) {
			mat = &v.materials[i]
			part.maps[1] = d.texture(m, mat.normal)
			part.maps[2] = d.texture(m, mat.mask)
			part.alpha = mat.alpha
		}
		if p.UVs != nil {
			part.maps[0] = d.texture(m, v.tex[p.Texture])
		}
		// Unit 1 belongs to the baked atlas. Unit 2 is shared by
		// static normals, HD terrain and suit masks on separate draws.
		if v.world != nil && i < v.world.ground && i < len(v.values) {
			part.maps[2] = d.texture(m, v.values[i].bump)
		}
		var vertices []float32
		var ground []terrainVertex
		if w := v.world; w != nil && w.land != nil && i == w.ground {
			if len(p.Normals) != len(p.Positions) || len(p.UVs) != len(p.Positions)/3*2 {
				return nil, fmt.Errorf("incomplete terrain vertex data")
			}
			ground = w.land.terrainVertices(p)
		} else {
			vertices = gpuVertices(p, mat)
		}
		var tiles []float32
		if w := v.world; ground == nil && w != nil && w.bake != nil && i < len(w.bake.tiles) && i < len(v.instances) {
			b := w.bake
			uv := b.uv[p]
			if (len(uv) == 0 || len(uv)*12 == len(vertices)) && len(b.tiles[i]) == len(v.instances[i]) {
				// World parts never use the suit tangent or normal map.
				for j, q := range uv {
					vertices[j*12+8], vertices[j*12+9] = q[0], q[1]
				}
				part.maps[1] = d.uploadTexture(m, b.atlas, false)
				tiles = b.tiles[i]
			}
		}
		part.vao = d.create("VertexArrays")
		d.call("BindVertexArray", part.vao)
		if ground != nil {
			stride := unsafe.Sizeof(terrainVertex{})
			part.vb = d.upload(glBuffer, len(ground)*int(stride), unsafe.Pointer(&ground[0]))
			d.call("VertexAttribPointer", 0, 3, 0x1406, 0, stride, 0)
			d.call("VertexAttribPointer", 1, 3, 0x1400, 1, stride, unsafe.Offsetof(terrainVertex{}.normal))
			d.call("VertexAttribPointer", 2, 2, 0x1406, 0, stride, unsafe.Offsetof(terrainVertex{}.uv))
			d.call("VertexAttribPointer", 3, 4, 0x1401, 1, stride, unsafe.Offsetof(terrainVertex{}.horizon))
		} else {
			part.vb = d.upload(glBuffer, len(vertices)*4, unsafe.Pointer(&vertices[0]))
			var offset uintptr
			for a, size := range []uintptr{3, 3, 2, 4} {
				d.call("VertexAttribPointer", uintptr(a), size, 0x1406, 0, 48, offset)
				offset += size * 4
			}
		}
		for a := uintptr(0); a < 4; a++ {
			d.call("EnableVertexAttribArray", a)
		}
		part.count = uintptr(len(p.Tris))
		if compactIndices(p) {
			short := make([]uint16, len(p.Tris))
			for j, index := range p.Tris {
				short[j] = uint16(index)
			}
			part.indexType = 0x1403
			part.ib = d.upload(glIndices, len(short)*2, unsafe.Pointer(&short[0]))
		} else {
			part.indexType = 0x1405
			part.ib = d.upload(glIndices, len(p.Tris)*4, unsafe.Pointer(&p.Tris[0]))
		}
		if i < len(v.instances) && len(v.instances[i]) != 0 {
			rows := v.instances[i]
			part.instances = d.upload(glBuffer, len(rows)*48, unsafe.Pointer(&rows[0]))
			part.copies = uintptr(len(rows))
			for j := uintptr(0); j < 3; j++ {
				d.call("EnableVertexAttribArray", 4+j)
				d.call("VertexAttribPointer", 4+j, 4, 0x1406, 0, 48, j*16)
				d.call("VertexAttribDivisor", 4+j, 1)
			}
		}
		if len(tiles) > 0 {
			part.tiles = d.upload(glBuffer, len(tiles)*4, unsafe.Pointer(&tiles[0]))
			d.call("EnableVertexAttribArray", 7)
			d.call("VertexAttribPointer", 7, 1, 0x1406, 0, 4, 0)
			d.call("VertexAttribDivisor", 7, 1)
		}
		if err := d.check("upload"); err != nil {
			return nil, err
		}
	}
	d.models[v.m] = m
	ready = true
	return m, nil
}

// Read only one depth sample on demand. Match the displayed map and
// use its actual framebuffer dimensions, including supersampling.
func (d *glPreview) pickMap(bg *MeshView, u, v float64) ([3]float64, bool) {
	if bg == nil || d.mapView != bg || !bg.fresh || bg.world == nil || !bg.world.overview ||
		d.models[bg.m] == nil || bg.w != d.width || bg.h != d.height ||
		!(u >= 0 && u < 1 && v >= 0 && v < 1) {
		return [3]float64{}, false
	}
	x, y := int(u*float64(d.width)), int(v*float64(d.height))
	depth := float32(1)
	d.data("ReadPixels", unsafe.Pointer(&depth), uintptr(x), uintptr(y), 1, 1, 0x1902, 0x1406)
	if d.check("map depth") != nil {
		return [3]float64{}, false
	}
	return mapPoint(d.mapCamera, x, y, depth)
}

func (d *glPreview) draw(v *MeshView, c *camera, bg *MeshView, scale float64) error {
	if d.rc == 0 {
		return fmt.Errorf("OpenGL preview is closed")
	}
	d.mapView = nil
	// Drop obsolete allocations before growing the framebuffer or loading
	// a replacement world. The map and suit share the active world's data.
	for model, cached := range d.models {
		if model != v.m && (bg == nil || model != bg.m) {
			d.release(cached)
			delete(d.models, model)
		}
	}
	if bg == nil || bg.world == nil || !bg.world.shadows {
		d.releaseSun()
	}
	if err := d.resize(v.w, v.h); err != nil {
		return err
	}
	d.call("Clear", 0x4100)
	sun := lightA
	if v.lightingGPU.color[3] > 0 {
		sun = v.lightingGPU.sun
	}
	if v.style.orbit {
		sun = v.sun
	} else if bg != nil && bg.world != nil && v != bg && v.lightingGPU.sun == worldSun {
		sun = [3]float64{dot3(worldSun, c.r), dot3(worldSun, c.u), dot3(worldSun, c.b)}
	}
	var params [15][4]float32
	params[11] = v.lightingGPU.color
	if bg != nil && bg.world != nil {
		if v != bg {
			params[12] = [4]float32{(v.lo[0]+v.hi[0])/2, v.lo[1], (v.lo[2]+v.hi[2])/2, v.hi[1]-v.lo[1]}
		}
		if v.lightingGPU.sun == worldSun || (v == bg && params[11][3] > 0) {
			params[13] = bg.world.horizonColor()
		}
	}
	for i, vec := range [][3]float64{c.r, c.u, c.b, c.eye, sun} {
		params[i] = [4]float32{float32(vec[0]), float32(vec[1]), float32(vec[2])}
	}
	params[0][3], params[1][3], params[2][3] = float32(c.f/c.cx), float32(c.f/c.cy), float32(c.near)
	params[4][3] = float32(v.style.light) / 100
	if params[11][3] > 0 {
		params[4][3] *= params[11][3]
	}
	if err := d.prepareSun(v, bg, &params); err != nil {
		return err
	}
	if bg != nil && bg.m != v.m {
		modelColor, modelGain := params[11], params[4][3]
		if bg.world != nil && v.lightingGPU.sun == worldSun {
			params[11] = bg.world.sceneEstimate(bg).color
			params[4][3] = float32(v.style.light) / 100
			if params[11][3] > 0 {
				params[4][3] *= params[11][3]
			}
		}
		params[5] = stageTransform(v, bg, scale)
		if err := d.renderParts(bg, &params, 0, v.style.metal, v.useValues); err != nil {
			return err
		}
		params[11], params[4][3] = modelColor, modelGain
		if bg.world != nil && bg.world.onTop {
			// Keep the scenery color and let the foreground self-occlude.
			d.call("Clear", 0x0100)
		}
	}
	params[5] = [4]float32{0, 0, 0, 1}
	if err := d.renderParts(v, &params, v.mode, v.style.metal, v.useValues); err != nil {
		return err
	}
	d.data("ReadPixels", unsafe.Pointer(&d.pixels[0]), 0, 0, uintptr(v.w), uintptr(v.h), 0x80e1, 0x1401)
	if err := d.check("readback"); err != nil {
		return err
	}
	if v.world != nil && v.world.overview {
		d.mapView, d.mapCamera = v, *c
	}
	// Transparent pixels retain the existing grid or image.
	for i, col := range d.pixels {
		if col>>24 != 0 {
			v.pix[i] = col & 0xffffff
		}
	}
	return nil
}

func (d *glPreview) renderParts(v *MeshView, params *[15][4]float32, mode int, metal, values bool) error {
	m, err := d.model(v)
	if err != nil {
		return err
	}
	// Replace just the nearby color texture, never the level geometry.
	var detail *terrainPatch
	var next *mipTexture
	if w := v.world; w != nil && w.hd && w.patch != nil && w.ground < len(v.off) && !v.off[w.ground] {
		detail, next = w.patch, w.patch.texture
	}
	if m.detail != next {
		if old := m.detail; old != nil {
			d.drop("Textures", m.textures[old])
			delete(m.textures, old)
		}
		m.detail = next
		d.texture(m, next)
	}
	gain := params[4][3]
	defer func() { params[4][3] = gain }()
	base := params[5]
	first, last := 0, 0
	if mode >= 2 {
		last = 1
	}
	if mode == 3 {
		first = 1
	}
	for pass := first; pass <= last; pass++ {
		params[7] = [4]float32{}
		if pass == 1 {
			d.call("PolygonMode", 0x408, 0x1b01)
			params[7][1], params[7][2] = 1, 1
			if mode == 2 {
				d.call("Enable", 0xbe2)
				params[7][2] = .4
			}
		} else if metal && mode != 1 {
			params[7][0] = 1
		}
		for i, p := range m.parts {
			if v.off[i] || p.count == 0 {
				continue
			}
			// Do not apply suit reflections or full studio exposure to scenery.
			params[4][3] = gain
			if v.world != nil {
				params[7][0] = -1 // Fixed world-space light, independent of the orbit lamp.
				params[4][3] = min(gain, 1.25)
			}
			params[3][3] = 0
			if p.copies != 0 {
				params[3][3] = 1
				if p.tiles != 0 && v.world != nil && v.world.baked && mode != 1 {
					params[3][3] = 2
					if len(v.world.bake.uv[v.m.Parts[i]]) == 0 {
						params[3][3] = 3
					}
				}
			}
			params[5] = v.partTransform(base, i)
			params[6] = [4]float32{}
			if detail != nil && i == v.world.ground && pass == 0 && mode != 1 {
				p.maps[2] = m.textures[detail.texture]
				params[7][0], params[9] = -2, detail.uv
			}
			if v.world != nil && i < v.world.ground && (!values || v.world.overview) {
				p.maps[2] = 0
			}
			for unit, id := range p.maps {
				d.call("ActiveTexture", uintptr(0x84c0+unit))
				d.call("BindTexture", glTexture, id)
				if id != 0 && mode != 1 {
					params[6][unit] = 1
				}
			}
			if p.alpha {
				params[6][3] = 1
			}
			params[7][3] = 0
			if params[7][0] != -2 && values && pass == 0 && mode != 1 && i < len(v.values) && v.values[i].used {
				mat := v.values[i]
				params[7][3] = 1
				params[8], params[9], params[10] = mat.tint, mat.specular, mat.emission
			}
			d.data("Uniform4fv", unsafe.Pointer(&params[0][0]), d.params, uintptr(len(params)))
			d.call("BindVertexArray", p.vao)
			if p.copies > 0 {
				d.call("DrawElementsInstanced", 4, p.count, p.indexType, 0, p.copies)
			} else {
				d.call("DrawElements", 4, p.count, p.indexType, 0)
			}
		}
		if pass == 1 {
			d.call("Disable", 0xbe2)
			d.call("PolygonMode", 0x408, 0x1b02)
		}
	}
	return d.check("draw")
}
