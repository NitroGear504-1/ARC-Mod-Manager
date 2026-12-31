# File formats

All numbers are big endian unless noted.

## Packages (`.pkg`)

| Place | Content |
| --- | --- |
| 0x00 | `02 00 01 00` |
| 0x18 | Number of ids, including those of other packages |
| 0x1C | Number of sections |
| 0x20 | Sections, 7 words each |

Words of a section: 0x1C, place in the file, size, kind, flags, size in the file
when compressed with zlib or 0, and 0x6F0 for compressed ones. Sections start at
multiples of 0x8000, compressed ones take a multiple of 0x10000.

Section 0 has the names: count, then id and offset for each, then text. Section 1
has the names of resources from other packages. They have the ids that are missing
in section 0, in order. Each section of objects is followed by its table (kind 1):
word 1 is the first id, word 2 the count, and from 0x10 there are 5 words for each
object: offset, size, type, unpacked size, end. The last word of the table is cut off.

The low half of the type is the alignment, the high half the kind (see `kinds.go`).
Objects with an alignment of 0x10 have the ids they refer to in front of them: a
count and the ids, right after the end of the object before.

## Textures

A texture has 8 bytes, then format, width, height and number of sizes for each
surface, then the number of surfaces. The pixels are in `<name>_StreamingSurfaces<n>`,
packed with LZF. Unpacked they are tiled like the console wants them, with 32-block
pitch, 4 KB levels and packed small levels.

Formats: 0 DXT1, 1 DXT3, 2 DXT3A, 3 DXT5, 6 DXN, 7 RGB565, 14 ARGB, 16 XRGB, 18 ABGR.

## Models

A model refers to its meshes, and a mesh to its vertex buffer, index buffer and
material. A vertex buffer has the number of vertices at 0x0C, the number of streams at
0x10 and 4 words for each stream: attributes, 5, stride, offset. Attributes, in order:
0x1 position (3 floats), 0x2 normal, 0x8 and 0x10 texture coordinates (2 halves),
0x800 weights, 0x1000 bones, 0x4000 tangent, 0x8000, 0x10000 and 0x800000 unknown.
Bytes of normals, weights and bones are in reverse order. Bones count within a list in
the mesh. Indices are strips with 0xFFFF between them.

## Properties

Names are stored as a hash (`HashID` in `hash.go`).

- **Property classes** (0x23) name the properties of entities and events, with type,
  offset and default value.
- **Entities** (0x36) are instances of these classes.
- **Registries** (0x21) are trees. Each node has name, value, type, index, parent, hash
  and children. Types: 0 group, 1 int, 2 float, 4 vector, 8 string, 9 id.
- **String tables** (0x2D) have a hash and UTF-8 text for each line.
- **Scripts** (0x0F) are Lua source, with padded length, length, text and path.

## Sound banks (`.fsb`)

FMOD FSB4, little endian, with XMA or MP3 data. MP3 sounds with more than two channels
are one mono stream per channel, and their frames take turns.

## Patches (`.arcmod`)

A zip file with `mod.json` and the data of each object. `diff` data is a list of offset,
length and bytes. Other data replaces the whole object. `orig` is the SHA-1 of the
original object.

## Films (.sfd)

CRI Sofdec, an MPEG-1 program stream of packs with 2048 bytes. The numbers in the
second kind of header are little-endian.

1. With sound: a pack with a system header for all streams. Then always one with a
   system header for the video alone. Both are filled up with padding (`be`).
2. A pack with a private stream (`bf`) of 2030 bytes. At 32 in the pack is
   `SofdecStream`, at 176 the number of streams, sounds and videos, at 180 the bytes
   a second, at 184 and 188 the milliseconds of the sound and the video, at 192 the
   number of pictures, at 196 the largest picture and at 200 the average. From 384
   on every stream has 64 bytes: a name of 12, a date of 12, its number, and for the
   video the size and the rate as in its header.
3. A pack with a private stream of 576 bytes, notes of the encoder as text.
4. Packs with 2018 bytes of video (`e0`) or 2016 of a sound (`c0` to `c4`). Sound
   comes before the first video that is decoded later.
5. A pack with the end code `b9`.

The video is plain MPEG-1 with a whole picture every 15. A film with `IDCPREC` in the
user data after its first header has the first coefficient of a block with that many
more bits (3 in the suit films), as TMPGEnc writes it. The sound is ADX with 48 kHz
and two channels. Cutscenes have one for each of the five languages.
