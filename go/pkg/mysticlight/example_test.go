package mysticlight_test

import (
	"fmt"
	"log"

	"github.com/wiless/jargb/go/pkg/mysticlight"
)

func ExampleReport50_ApplyZone() {
	rep := mysticlight.NewReport50()

	mode := mysticlight.ModeBreathing
	spd := mysticlight.SpeedMedium
	bri := uint8(5)

	err := rep.ApplyZone(mysticlight.ZoneOptions{
		Zone:       mysticlight.ZoneJARGB1,
		Mode:       &mode,
		Colors:     []mysticlight.RGB{{R: 0x00, G: 0xAA, B: 0xFF}},
		Speed:      &spd,
		Brightness: &bri,
	})
	if err != nil {
		log.Fatal(err)
	}

	// Keep changes in RAM (volatile); pass true to persist to motherboard flash.
	rep.SetPersist(false)

	slot := rep.Slot(int(mysticlight.ZoneJARGB1))
	fmt.Printf("zone=%s mode=%s color=#%s speed=%s bri=%d/5 persist=%v\n",
		mysticlight.ZoneJARGB1, slot.Mode, slot.Colors[0].Hex(),
		slot.Flags.Speed, slot.Flags.Brightness, rep.Persist())

	// Output:
	// zone=jargb1 mode=Breathing color=#00aaff speed=medium bri=5/5 persist=false
}

func ExampleParseColors() {
	colors, err := mysticlight.ParseColors("red, #00aaff, 0x00ff00")
	if err != nil {
		log.Fatal(err)
	}
	for _, c := range colors {
		fmt.Println("#" + c.Hex())
	}

	// Output:
	// #ff0000
	// #00aaff
	// #00ff00
}

func ExampleReport50_ToPreset() {
	rep := mysticlight.NewReport50()
	mode := mysticlight.ModeMeteor
	_ = rep.ApplyZone(mysticlight.ZoneOptions{
		Zone:   mysticlight.ZoneJARGB3,
		Mode:   &mode,
		Colors: []mysticlight.RGB{{R: 0xFF, G: 0x00, B: 0xFF}},
	})

	preset := rep.ToPreset()
	fmt.Println(preset.Zones["jargb3"].Mode, preset.Zones["jargb3"].Colors)

	// Output:
	// meteor [ff00ff]
}
