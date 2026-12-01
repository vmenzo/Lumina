package storage

import (
	"context"
	"lumina-imagehost/internal/config"
	"testing"
)

func testProfile(t *testing.T, name string) *R2Driver {
	t.Helper()
	driver, err := NewS3DriverFromProfile(context.Background(), name, "http://127.0.0.1:9000", "us-east-1", "bucket", "access", "secret", "")
	if err != nil {
		t.Fatal(err)
	}
	return driver
}
func TestStorageRoutingAndDisabledReads(t *testing.T) {
	cfg := &config.Config{LocalEnabled: true, LocalStoragePath: t.TempDir(), SmartRouteThresholdMB: 5}
	router, err := NewRouter(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	first := testProfile(t, "first")
	second := testProfile(t, "second")
	router.profiles = map[string]*R2Driver{"first": first, "second": second}
	router.activeProfiles = map[string]bool{"first": true, "second": true}
	router.defaultProfile = "first"
	for _, tc := range []struct {
		name    string
		size    int64
		allowed []string
		want    string
		fail    bool
	}{
		{"smart", 1, []string{"local", "r2"}, "local", false},
		{"smart", 6 * 1024 * 1024, []string{"local", "r2"}, "first", false},
		{"smart", 6 * 1024 * 1024, []string{"local"}, "local", false},
		{"second", 1, []string{"r2"}, "second", false},
		{"second", 1, []string{"local"}, "", true},
		{"unknown", 1, nil, "", true},
		{"r2", 1, nil, "", true},
	} {
		driver, err := router.ResolveEngine(tc.name, tc.allowed, tc.size)
		if tc.fail {
			if err == nil {
				t.Errorf("%s should fail", tc.name)
			}
			continue
		}
		if err != nil || driver.Name() != tc.want {
			t.Errorf("%s -> %v, %v; want %s", tc.name, driver, err, tc.want)
		}
	}
	router.defaultProfile = "second"
	driver, err := router.ResolveEngine("smart", nil, 6*1024*1024)
	if err != nil || driver.Name() != "second" {
		t.Fatal("switching default kept stale profile")
	}
	router.activeProfiles["first"] = false
	if _, err := router.ResolveEngine("first", nil, 1); err == nil {
		t.Fatal("disabled profile allowed uploads")
	}
	if driver, err := router.GetDriver("first"); err != nil || driver != first {
		t.Fatal("disabled profile must remain readable")
	}
	for _, option := range router.Options([]string{"r2"}) {
		if option.Name == "first" || option.Name == "local" {
			t.Fatal("disabled/unauthorized option exposed")
		}
	}
	router.ApplySettings(map[string]any{"smart_route_threshold_mb": float64(1)})
	driver, err = router.ResolveEngine("smart", nil, 2*1024*1024)
	if err != nil || driver.Name() != "second" {
		t.Fatal("updated threshold not applied")
	}
	router.defaultProfile = ""
	if _, err := router.ResolveEngine("r2", nil, 1); err == nil {
		t.Fatal("profile must not change meaning of the built-in r2 engine")
	}
}

func TestProfilesSharingBucketHaveSameLocation(t *testing.T) {
	source := testProfile(t, "source")
	target := testProfile(t, "target")
	if !sameStorageLocation(source, target) {
		t.Fatal("profile names must not affect physical location")
	}
	target.bucket = "other-bucket"
	if sameStorageLocation(source, target) {
		t.Fatal("different buckets must remain separate")
	}
}
