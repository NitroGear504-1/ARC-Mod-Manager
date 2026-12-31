// SPDX-License-Identifier: GPL-3.0-only

package main

const (
	kVB          = 0x00
	kIB          = 0x01
	kMesh        = 0x02
	kShader      = 0x03
	kMaterial    = 0x04
	kSkeleton    = 0x07
	kModel       = 0x08
	kTexture     = 0x0a
	kSurface     = 0x0b
	kScript      = 0x0f
	kRegistry    = 0x21
	kClasses     = 0x23
	kParticles   = 0x26
	kStrings     = 0x2d
	kEntities    = 0x36
	kSurfaceHigh = 0x37
	kSurfaceLow  = 0x43
	kVBData      = 0x44
	kIBData      = 0x45
)

var kindNames = map[int]string{
	kVB: "VertexBuffer", kIB: "IndexBuffer", kMesh: "Mesh", kShader: "Shader", kMaterial: "Material",
	0x05: "VertexShader", 0x06: "PixelShader", kSkeleton: "Skeleton", kModel: "Model", kTexture: "Texture",
	kSurface: "TextureSurface", 0x0c: "ShaderConstants", 0x0d: "TerrainLayer", 0x0e: "Terrain",
	kScript: "Script", 0x10: "Component", 0x13: "StateMachine", 0x1a: "WorldMeshes", kRegistry: "Registry",
	kClasses: "PropertyClasses", kParticles: "ParticleEffect", 0x27: "Physics", 0x29: "TerrainStream",
	0x2a: "MegaTexture", 0x2c: "TerrainAtlas", kStrings: "StringTable", 0x2e: "Ragdoll",
	0x2f: "DestructionAnimation", 0x30: "Animation", 0x31: "CharacterSkeleton", 0x32: "HavokFileList",
	0x33: "HavokProject", 0x34: "HavokCharacter", 0x35: "Behavior", kEntities: "Entities",
	kSurfaceHigh: "TextureSurfaceHigh", 0x39: "Font", 0x3a: "Collision", 0x3b: "SoundProject", 0x3c: "Sky",
	0x3d: "DestructiblePhysics", 0x3e: "Destructible", 0x3f: "CameraAnimation", 0x41: "TerrainAtlasTexture",
	kSurfaceLow: "TextureSurfaceLow", kVBData: "VertexData", kIBData: "IndexData", 0x46: "TerrainCollision",
}
