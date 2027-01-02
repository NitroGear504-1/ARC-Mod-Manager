// SPDX-License-Identifier: GPL-3.0-only

package main

// Terrain never uses a tangent frame. Keep positions and atlas coordinates
// at full precision for the depth picker and the moving HD window.
type terrainVertex struct {
	position [3]float32
	normal   [4]int8
	uv       [2]float32
	horizon  [4]uint8
}

func (l *worldLand) terrainVertices(p *MeshPart) []terrainVertex {
	out := make([]terrainVertex, len(p.Positions)/3)
	const batch = 2048
	parallel((len(out)+batch-1)/batch, func(from, to int) {
		end := min(to*batch, len(out))
		for i := from * batch; i < end; i++ {
			dst := &out[i]
			copy(dst.position[:], p.Positions[3*i:])
			copy(dst.uv[:], p.UVs[2*i:])
			for k, n := range p.Normals[3*i : 3*i+3] {
				dst.normal[k] = int8(snorm(n))
			}
			x, z := int(dst.position[0]/l.step+.5), int(dst.position[2]/l.step+.5)
			sun, sky := l.horizon(x, z)
			dst.horizon[0], dst.horizon[1] = uint8(sun*255+.5), uint8(sky*255+.5)
		}
	})
	return out
}

// The caller validates the indices against the vertex count before upload.
func compactIndices(p *MeshPart) bool {
	return len(p.Positions)/3 <= 1<<16
}
