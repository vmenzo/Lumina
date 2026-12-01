package handlers

import "testing"

func TestStorageProfileValidation(t *testing.T) {
	valid := StorageProfile{Name: "minio-main", Provider: "minio", Endpoint: "http://minio:9000", Region: "us-east-1", Bucket: "images", AccessKeyID: "access", SecretAccessKey: "secret", IsActive: true}
	for _, name := range []string{"r2", "local", "smart", "auto", "this-name-is-too-long", "Uppercase", "../escape"} {
		sp := valid
		sp.Name = name
		if validateStorageProfile(&sp) == nil {
			t.Errorf("accepted reserved/invalid name %q", name)
		}
	}
	for _, endpoint := range []string{"file:///tmp/private", "https://user:secret@example.com", "https://example.com?token=secret"} {
		sp := valid
		sp.Endpoint = endpoint
		if validateStorageProfile(&sp) == nil {
			t.Error("accepted unsafe endpoint")
		}
	}
	sp := valid
	sp.IsDefault = true
	sp.IsActive = false
	if validateStorageProfile(&sp) == nil {
		t.Fatal("disabled default accepted")
	}
	sp = valid
	sp.Region = ""
	sp.Endpoint += "/"
	if err := validateStorageProfile(&sp); err != nil || sp.Region != "auto" || sp.Endpoint != "http://minio:9000" {
		t.Fatalf("normalization failed: %v", err)
	}
}
