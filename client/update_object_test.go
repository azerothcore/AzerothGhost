package client

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

// Wire values written by AzerothCore (MoveSplineFlag.h), kept apart from the parser's own
// constants so a wrong constant cannot agree with itself.
const (
	testMoveFlagSplineEnabled uint32 = 0x08000000
	testUpdateFlagLiving      uint16 = 0x0020
	acSplineFinalPoint        uint32 = 0x00008000
	acSplineFinalTarget       uint32 = 0x00010000
	acSplineFinalAngle        uint32 = 0x00020000
	acSplineCyclic            uint32 = 0x00080000
)

// writeLivingUnitCreate appends a CREATE_OBJECT2 block for a living unit at (x, y, z) carrying
// OBJECT_FIELD_ENTRY. writeSpline, when set, writes the spline block and enables it in the
// movement flags; the layout follows AzerothCore's Movement::PacketBuilder::WriteCreate.
func writeLivingUnitCreate(buf *bytes.Buffer, guid uint64, entry uint32, x, y, z float32, writeSpline func(*bytes.Buffer)) {
	le := binary.LittleEndian
	buf.WriteByte(UpdateTypeCreateObject2)
	writePackedGUID(buf, guid)
	buf.WriteByte(ObjectTypeUnit)

	moveFlags := uint32(0)
	if writeSpline != nil {
		moveFlags = testMoveFlagSplineEnabled
	}
	binary.Write(buf, le, testUpdateFlagLiving)
	binary.Write(buf, le, moveFlags)
	binary.Write(buf, le, uint16(0)) // moveFlags2
	binary.Write(buf, le, uint32(0)) // time
	binary.Write(buf, le, [4]float32{x, y, z, 0})
	binary.Write(buf, le, uint32(0)) // fall time
	binary.Write(buf, le, [9]float32{2.5, 7, 4.5, 4.7, 2.5, 7, 4.5, 3.14, 3.14})
	if writeSpline != nil {
		writeSpline(buf)
	}

	buf.WriteByte(1) // update mask blocks
	binary.Write(buf, le, uint32(1)<<UnitFieldEntry)
	binary.Write(buf, le, entry)
}

// writeCreateSpline writes a two-node spline whose final facing is set by facingFlag.
func writeCreateSpline(facingFlag uint32) func(*bytes.Buffer) {
	return func(buf *bytes.Buffer) {
		le := binary.LittleEndian
		binary.Write(buf, le, facingFlag|acSplineCyclic)
		switch facingFlag {
		case acSplineFinalAngle:
			binary.Write(buf, le, float32(1.5))
		case acSplineFinalTarget:
			binary.Write(buf, le, uint64(0xF130000000000001))
		case acSplineFinalPoint:
			binary.Write(buf, le, [3]float32{1, 2, 3})
		}
		binary.Write(buf, le, int32(100))  // time passed
		binary.Write(buf, le, int32(2000)) // duration
		binary.Write(buf, le, uint32(7))   // spline id
		binary.Write(buf, le, [3]float32{1, 1, 0})
		binary.Write(buf, le, int32(0)) // effect start time
		binary.Write(buf, le, uint32(2))
		binary.Write(buf, le, [6]float32{10, 20, 30, 40, 50, 60})
		buf.WriteByte(0)                           // spline mode
		binary.Write(buf, le, [3]float32{0, 0, 0}) // final destination (zero when cyclic)
	}
}

// A create whose spline ends on a facing must not shift the stream: the next block in the
// packet still lands in the object cache with its own position and entry.
func TestHandleUpdateObject_SplineFinalFacingKeepsStreamInSync(t *testing.T) {
	const (
		movingGUID = uint64(0xF130008176000292)
		nextGUID   = uint64(0xF1300081D40002D2)
	)
	for _, tc := range []struct {
		name string
		flag uint32
	}{
		{"final angle", acSplineFinalAngle},
		{"final target", acSplineFinalTarget},
		{"final point", acSplineFinalPoint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			binary.Write(&buf, binary.LittleEndian, uint32(2))
			writeLivingUnitCreate(&buf, movingGUID, 33142, 420.7, -15.4, 409.8, writeCreateSpline(tc.flag))
			writeLivingUnitCreate(&buf, nextGUID, 33236, 340.1, 55.5, 410.2, nil)

			w := NewWorldClient("u", nil, func(string, ...interface{}) {})
			w.handleUpdateObject(buf.Bytes())

			next := w.GetObject(nextGUID)
			if next == nil {
				t.Fatal("block after the spline create was not parsed")
			}
			if next.Entry != 33236 || next.PosX != 340.1 || next.PosY != 55.5 || next.PosZ != 410.2 {
				t.Fatalf("block after the spline create misparsed: entry=%d pos=(%v, %v, %v)", next.Entry, next.PosX, next.PosY, next.PosZ)
			}
			if moving := w.GetObject(movingGUID); moving == nil || moving.Entry != 33142 {
				t.Fatalf("spline create misparsed: %+v", moving)
			}
		})
	}
}

// A GUID list count that the packet cannot hold ends the parse instead of looping over it.
func TestHandleUpdateObject_ImpossibleGUIDListCountReturns(t *testing.T) {
	for _, updateType := range []uint8{UpdateTypeOutOfRangeObjects, UpdateTypeNearObjects} {
		var buf bytes.Buffer
		binary.Write(&buf, binary.LittleEndian, uint32(1))
		buf.WriteByte(updateType)
		binary.Write(&buf, binary.LittleEndian, uint32(0x8B000000))

		w := NewWorldClient("u", nil, func(string, ...interface{}) {})
		done := make(chan struct{})
		go func() {
			w.handleUpdateObject(buf.Bytes())
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("update type %d: GUID list count 0x8B000000 kept the parser looping", updateType)
		}
	}
}

// A values update for an untracked player is skipped, and a player's mask has 42 words: every
// word must be read, or the next block in the packet is lost.
func TestHandleUpdateObject_SkippedPlayerValuesKeepStreamInSync(t *testing.T) {
	const (
		playerGUID = uint64(0x990)
		mobGUID    = uint64(0xF130003B69000F0A)
		targetLow  = uint32(0x990)
	)
	le := binary.LittleEndian
	w := NewWorldClient("u", nil, func(string, ...interface{}) {})

	var create bytes.Buffer
	binary.Write(&create, le, uint32(1))
	writeLivingUnitCreate(&create, mobGUID, 15209, 1, 2, 3, nil)
	w.handleUpdateObject(create.Bytes())

	var buf bytes.Buffer
	binary.Write(&buf, le, uint32(2))
	buf.WriteByte(UpdateTypeValues)
	writePackedGUID(&buf, playerGUID)
	buf.WriteByte(42)
	for i := 0; i < 42; i++ {
		mask := uint32(0)
		if i == 1 || i == 40 {
			mask = 1
		}
		binary.Write(&buf, le, mask)
	}
	binary.Write(&buf, le, [2]uint32{0x80000, 7})

	buf.WriteByte(UpdateTypeValues)
	writePackedGUID(&buf, mobGUID)
	buf.WriteByte(1)
	binary.Write(&buf, le, uint32(1)<<UnitFieldTarget)
	binary.Write(&buf, le, targetLow)
	w.handleUpdateObject(buf.Bytes())

	mob := w.GetObject(mobGUID)
	if mob == nil {
		t.Fatal("tracked unit dropped from the cache")
	}
	if got := mob.Value(UnitFieldTarget); got != targetLow {
		t.Fatalf("unit target after a skipped 42-word player update = 0x%X, want 0x%X", got, targetLow)
	}
}
