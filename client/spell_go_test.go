package client

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func spellGoPacket(caster, casterUnit uint64, spellID uint32) []byte {
	var buf bytes.Buffer
	writePackedGUID(&buf, caster)
	writePackedGUID(&buf, casterUnit)
	buf.WriteByte(1) // cast count
	binary.Write(&buf, binary.LittleEndian, spellID)
	binary.Write(&buf, binary.LittleEndian, uint32(0x100)) // cast flags
	return buf.Bytes()
}

// AzerothCore's Spell::SendSpellGo writes the cast item as the caster of an item use and the
// player as the casting unit; the cast is still the player's.
func TestHandleSpellGo_ReportsPlayerCasts(t *testing.T) {
	const (
		player = uint64(0x2C)
		item   = uint64(0x40000000000072C0)
		other  = uint64(0xF130002CE800012D)
	)
	for _, tc := range []struct {
		name               string
		caster, casterUnit uint64
		want               bool
	}{
		{"own spell", player, player, true},
		{"own item use", item, player, true},
		{"another unit's spell", other, other, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := NewWorldClient("u", nil, func(string, ...interface{}) {})
			w.charGUID = player
			var got []uint32
			w.AddSpellCastResultHook(func(spellID uint32, success bool, _ uint8) {
				if success {
					got = append(got, spellID)
				}
			})
			w.handleSpellGo(spellGoPacket(tc.caster, tc.casterUnit, 23136))
			if reported := len(got) == 1 && got[0] == 23136; reported != tc.want {
				t.Fatalf("success reported=%v (spells %v), want %v", reported, got, tc.want)
			}
		})
	}
}
