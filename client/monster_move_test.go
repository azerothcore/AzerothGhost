package client

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

// Wire values written by AzerothCore (MoveSplineFlag.h), see the facing flags in
// update_object_test.go.
const (
	acSplineFalling    uint32 = 0x00000200
	acSplineParabolic  uint32 = 0x00000800
	acSplineFlying     uint32 = 0x00002000
	acSplineCatmullrom uint32 = 0x00040000
	acSplineAnimation  uint32 = 0x00200000
)

// writeMonsterMove builds a SMSG_MONSTER_MOVE without facing. The layout follows AzerothCore's
// Movement::PacketBuilder::WriteMonsterMove.
func writeMonsterMove(guid uint64, flags uint32, duration int32, start [3]float32, path ...[3]float32) []byte {
	le := binary.LittleEndian
	var buf bytes.Buffer
	writePackedGUID(&buf, guid)
	buf.WriteByte(0) // voluntary vehicle exit
	binary.Write(&buf, le, start)
	binary.Write(&buf, le, uint32(7)) // spline id
	buf.WriteByte(0)                  // MonsterMoveNormal
	binary.Write(&buf, le, flags)
	if flags&acSplineAnimation != 0 {
		buf.WriteByte(3)                 // animation id
		binary.Write(&buf, le, int32(0)) // effect start time
	}
	binary.Write(&buf, le, duration)
	if flags&acSplineParabolic != 0 {
		binary.Write(&buf, le, float32(11.2)) // vertical acceleration
		binary.Write(&buf, le, int32(0))      // effect start time
	}

	last := len(path) - 1
	binary.Write(&buf, le, uint32(len(path)))
	if flags&(acSplineFlying|acSplineCatmullrom) != 0 {
		binary.Write(&buf, le, path)
		return buf.Bytes()
	}
	binary.Write(&buf, le, path[last])
	for range path[:last] {
		binary.Write(&buf, le, uint32(0)) // packed offset from the middle
	}
	return buf.Bytes()
}

func TestHandleMonsterMove_SplineFlags(t *testing.T) {
	const guid = uint64(0xF13000408C00023D)
	start := [3]float32{-11160, -1916, 232}
	mid := [3]float32{-11162, -1914, 240}
	dest := [3]float32{-11164.8, -1912, 233.1}

	for _, tc := range []struct {
		name  string
		flags uint32
	}{
		{"linear", 0},
		{"falling", acSplineFalling},
		{"parabolic", acSplineParabolic},
		{"animation", acSplineAnimation},
		{"flying", acSplineFlying},
		{"catmullrom", acSplineCatmullrom},
		{"flying parabolic", acSplineFlying | acSplineParabolic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := NewWorldClient("u", nil, func(string, ...interface{}) {})
			w.handleMonsterMove(writeMonsterMove(guid, tc.flags, 507, start, mid, dest))

			obj := w.GetObject(guid)
			if obj == nil {
				t.Fatal("unit not in the object cache")
			}
			if got := [3]float32{obj.DestX, obj.DestY, obj.DestZ}; got != dest {
				t.Errorf("destination = %v, want %v", got, dest)
			}
			if obj.MoveDuration != 507*time.Millisecond {
				t.Errorf("duration = %v, want 507ms", obj.MoveDuration)
			}
		})
	}
}

// A pull or jump moves the player with a parabolic spline, and the client reports the
// destination as its own position.
func TestHandleMonsterMove_SelfJumpLandsAtDestination(t *testing.T) {
	const guid = uint64(0x26)
	dest := [3]float32{-11164.8, -1912, 233.1}

	w := NewWorldClient("u", nil, func(string, ...interface{}) {})
	w.charGUID = guid
	w.handleMonsterMove(writeMonsterMove(guid, acSplineParabolic, 507, [3]float32{-11160, -1916, 232}, dest))

	if x, y, z, _, _ := w.Position(); [3]float32{x, y, z} != dest {
		t.Errorf("position = (%v, %v, %v), want %v", x, y, z, dest)
	}
}
