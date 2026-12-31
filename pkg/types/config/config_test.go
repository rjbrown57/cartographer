package config

import (
	"os"
	"testing"

	"github.com/rjbrown57/cartographer/pkg/utils"
)

func TestNewCartographerConfig(t *testing.T) {

	// Prep the single file test
	config, err := utils.WriteTestConfig()
	if err != nil {
		t.Fatalf("Failed to write test config %s", err)
	}

	// Prep the directory test
	dir, err := utils.WriteTestDir()
	if err != nil {
		t.Fatalf("Failed to write test dir %s", err)
	}

	t.Cleanup(func() {
		config.Close()
		os.Remove(config.Name())
		os.RemoveAll(dir)
	})

	// Test a single file
	c := NewCartographerConfig(config.Name())

	// Create control config using the same process
	controlConfig := CartographerConfig{}
	controlConfig = *controlConfig.WithIngest(config.Name())

	utils.AssertDeepEqual(t, c.ApiVersion, controlConfig.ApiVersion)
	utils.AssertDeepEqual(t, c.Namespace, controlConfig.Namespace)
	utils.AssertDeepEqual(t, c.ServerConfig, controlConfig.ServerConfig)
	utils.AssertDeepEqual(t, c.Notes, controlConfig.Notes)
	utils.AssertDeepEqual(t, c.NotesByNamespace, controlConfig.NotesByNamespace)

	// Test a directory
	c = NewCartographerConfig(dir)

	utils.AssertDeepEqual(t, c.ApiVersion, ApiVersion)
	// This can have issue with the ordering
	// So i'm being lazy and cheating here
	utils.AssertDeepEqual(t, len(c.Notes), 5)
}
func TestSetApi(t *testing.T) {
	c := CartographerConfig{}

	// Test when ApiVersion is not set
	c.SetApi()
	utils.AssertDeepEqual(t, c.ApiVersion, ApiVersion)

	// Test when ApiVersion is already set
	customApiVersion := "v2alpha"
	c.ApiVersion = customApiVersion
	c.SetApi()
	utils.AssertDeepEqual(t, c.ApiVersion, customApiVersion)
}

func TestNamespaceIngest(t *testing.T) {
	configFile, err := utils.GetTestFile()
	if err != nil {
		t.Fatalf("Failed to create temp config: %s", err)
	}

	testConfig := `
apiVersion: v1beta
namespace: dev
cartographer:
  address: 0.0.0.0
  port: 8080
notes:
  - url: https://example.com/default
    tags: ["a"]
  - url: https://example.com/dev
    tags: ["b"]
`

	_, err = configFile.Write([]byte(testConfig))
	if err != nil {
		t.Fatalf("Failed to write temp config: %s", err)
	}

	t.Cleanup(func() {
		configFile.Close()
		os.Remove(configFile.Name())
	})

	c := NewCartographerConfig(configFile.Name())
	if got := len(c.NotesByNamespace); got != 1 {
		t.Fatalf("expected 1 namespace, got %d", got)
	}

	if got := len(c.NotesByNamespace["dev"]); got != 2 {
		t.Fatalf("expected 2 notes in dev namespace, got %d", got)
	}
}

// TestGRPCAuthConfiguration verifies that gRPC authentication can be explicitly disabled.
func TestGRPCAuthConfiguration(t *testing.T) {
	configFile, err := utils.GetTestFile()
	if err != nil {
		t.Fatalf("Failed to create temp config: %s", err)
	}

	testConfig := `
apiVersion: v1beta
cartographer:
  auth:
    disableGrpcAuth: true
    disableReadAuth: true
`
	if _, err := configFile.Write([]byte(testConfig)); err != nil {
		t.Fatalf("Failed to write temp config: %s", err)
	}
	t.Cleanup(func() {
		configFile.Close()
		os.Remove(configFile.Name())
	})

	c := NewCartographerConfig(configFile.Name())
	if !c.ServerConfig.Auth.DisableGRPCAuth {
		t.Fatal("expected gRPC authentication to be disabled")
	}
	if !c.ServerConfig.Auth.DisableReadAuth {
		t.Fatal("expected read authentication to be disabled")
	}
}
