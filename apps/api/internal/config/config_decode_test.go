package config

import (
	"strings"
	"testing"
)

func TestImageDecodeMemoryMBParsing(t *testing.T) {
	for v, want := range map[string]int64{"": DefaultImageDecodeMemoryMB, "256": 256, "0": -1, "-5": -1, "lots": -1} {
		t.Setenv("IMAGE_DECODE_MEMORY_MB", v)
		if got := Load().ImageDecodeMemoryMB; got != want {
			t.Errorf("IMAGE_DECODE_MEMORY_MB=%q: got %d, want %d", v, got, want)
		}
	}
	for _, mb := range []int64{-1, maxImageDecodeMemoryMB + 1} {
		c := validConfig()
		c.ImageDecodeMemoryMB = mb
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "IMAGE_DECODE_MEMORY_MB") {
			t.Errorf("IMAGE_DECODE_MEMORY_MB=%d: want validation error, got %v", mb, err)
		}
	}
	c := validConfig()
	c.ImageDecodeMemoryMB = 512
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
}
