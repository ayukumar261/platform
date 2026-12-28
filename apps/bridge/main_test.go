package main

import (
	// Standard Library
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Test Environment
var testEnvironment = map[string]string{
	"NATS_URL":           "nats://127.0.0.1:1",
	"LIVEKIT_URL":        "ws://127.0.0.1:1",
	"LIVEKIT_API_KEY":    "test-api-key",
	"LIVEKIT_API_SECRET": "test-api-secret",
	"KAMAILIO_HOST":      "kamailio",
	"KAMAILIO_PORT":      "5070",
	"CARTESIA_API_KEY":   "test-cartesia-key",
	"BRIDGE_PORT":        "0",
}

// Test Configuration
var testConfiguration = Configuration{
	NATSURL:          "nats://127.0.0.1:1",
	LiveKitURL:       "ws://127.0.0.1:1",
	LiveKitAPIKey:    "test-api-key",
	LiveKitAPISecret: "test-api-secret",
	KamailioHost:     "kamailio",
	KamailioPort:     "5070",
	CartesiaAPIKey:   "test-cartesia-key",
	BridgePort:       "0",
}

type testBridge struct {
	url     string
	command *exec.Cmd
	logs    *strings.Builder
}

// setTestEnvironment sets every variable from testEnvironment.
//
// Parameters:
//   - t: restores the variables when the test ends
func setTestEnvironment(t *testing.T) {
	t.Helper()
	for name, value := range testEnvironment {
		t.Setenv(name, value)
	}
}

// clearTestEnvironment unsets every variable from testEnvironment.
//
// Parameters:
//   - t: restores the variables when the test ends
func clearTestEnvironment(t *testing.T) {
	t.Helper()
	setTestEnvironment(t)
	for name := range testEnvironment {
		os.Unsetenv(name)
	}
}

// writeEnvironmentFile writes a .env file that is deleted when the test ends.
//
// Parameters:
//   - t: fails the test if the file cannot be written
//   - contents: the text to write
//
// Returns:
//   - the path of the file
func writeEnvironmentFile(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// startLiveKit points LIVEKIT_URL at a local server.
//
// Parameters:
//   - t: closes the server when the test ends
//   - handler: answers each request in place of LiveKit
func startLiveKit(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	t.Setenv("LIVEKIT_URL", strings.Replace(server.URL, "http://", "ws://", 1))
}

// newBridgeCommand prepares a process that runs main for up to ten seconds.
//
// Parameters:
//   - t: stops the process when the test ends
//
// Returns:
//   - a command that runs TestBridgeProcess on its own
//   - the buffer that receives the bridge's logs
func newBridgeCommand(t *testing.T) (*exec.Cmd, *strings.Builder) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBridgeProcess$")
	t.Cleanup(func() {
		cancel()
		command.Wait()
	})

	// Run in an empty folder without a .env file
	command.Dir = filepath.Join(t.TempDir(), "apps", "bridge")
	if err := os.MkdirAll(command.Dir, 0700); err != nil {
		t.Fatal(err)
	}
	command.Env = append(os.Environ(), "BRIDGE_TEST_MAIN=1")

	// Keep the logs
	var logs strings.Builder
	command.Stdout = &logs
	command.Stderr = &logs
	return command, &logs
}

// startBridge runs a bridge that is ready for requests.
//
// Parameters:
//   - t: stops the bridge when the test ends
//
// Returns:
//   - the running bridge
func startBridge(t *testing.T) *testBridge {
	t.Helper()

	// Accept every LiveKit request with an empty response
	setTestEnvironment(t)
	startLiveKit(t, func(http.ResponseWriter, *http.Request) {})

	// Find a free port
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	t.Setenv("BRIDGE_PORT", address[strings.LastIndex(address, ":")+1:])

	// Start the bridge
	command, logs := newBridgeCommand(t)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}

	// Wait until the bridge accepts connections
	for range 200 {
		if conn, err := net.Dial("tcp", address); err == nil {
			conn.Close()
			return &testBridge{url: "http://" + address, command: command, logs: logs}
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Show why the bridge did not start
	command.Process.Kill()
	command.Wait()
	t.Fatalf("expected the bridge to start, got %s", logs)
	return nil
}

// expectStartupFailure runs a bridge, and fails the test unless it stops with
// exit code 1 and logs why.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - message: the last thing the bridge should log
func expectStartupFailure(t *testing.T, message string) {
	t.Helper()
	command, logs := newBridgeCommand(t)
	command.Run()

	// Check the exit code
	if code := command.ProcessState.ExitCode(); code != 1 {
		t.Errorf("expected exit code 1, got %d", code)
	}

	// Check the last log line says why
	if !strings.HasSuffix(logs.String(), `"message":"`+message+"\"}\n") {
		t.Errorf("expected the last log to be %q, got %s", message, logs)
	}
}

func TestLoadConfigurationFromEnvironment(t *testing.T) {
	// Start with every variable and no file
	setTestEnvironment(t)
	missingFile := filepath.Join(t.TempDir(), ".env")

	// Load the configuration
	configuration, err := loadConfiguration(missingFile)
	if err != nil {
		t.Fatal(err)
	}

	// Check every setting
	if configuration != testConfiguration {
		t.Errorf("expected %+v, got %+v", testConfiguration, configuration)
	}
}

func TestLoadConfigurationFromFile(t *testing.T) {
	// Start with every variable in a file
	clearTestEnvironment(t)
	var contents string
	for name, value := range testEnvironment {
		contents += name + "=" + value + "\n"
	}
	file := writeEnvironmentFile(t, contents)

	// Load the configuration
	configuration, err := loadConfiguration(file)
	if err != nil {
		t.Fatal(err)
	}

	// Check every setting
	if configuration != testConfiguration {
		t.Errorf("expected %+v, got %+v", testConfiguration, configuration)
	}
}

func TestLoadConfigurationPrefersEnvironmentOverFile(t *testing.T) {
	// Start with a different API key in a file
	setTestEnvironment(t)
	file := writeEnvironmentFile(t, "LIVEKIT_API_KEY=file-api-key")

	// Load the configuration
	configuration, err := loadConfiguration(file)
	if err != nil {
		t.Fatal(err)
	}

	// Check the environment's API key was used
	if configuration.LiveKitAPIKey != "test-api-key" {
		t.Errorf("expected API key test-api-key, got %s", configuration.LiveKitAPIKey)
	}
}

func TestLoadConfigurationReportsMissingVariables(t *testing.T) {
	// Start without any variables
	clearTestEnvironment(t)

	// Load the configuration
	_, err := loadConfiguration("")
	if err == nil {
		t.Fatal("expected an error for missing variables")
	}

	// Check the error names every variable
	for name := range testEnvironment {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("expected an error that names %s, got %v", name, err)
		}
	}
}

func TestLoadConfigurationRejectsBlankVariables(t *testing.T) {
	// List every variable
	for name := range testEnvironment {
		t.Run(name, func(t *testing.T) {
			// Start with one blank variable
			setTestEnvironment(t)
			t.Setenv(name, " \t\n")

			// Check the error names the variable
			if _, err := loadConfiguration(""); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("expected an error that names %s, got %v", name, err)
			}
		})
	}
}

func TestLoadConfigurationRejectsMalformedFile(t *testing.T) {
	// Start with a file that is missing a quote
	setTestEnvironment(t)
	file := writeEnvironmentFile(t, `LIVEKIT_URL="unterminated`)

	// Check the file is rejected
	if _, err := loadConfiguration(file); err == nil {
		t.Error("expected an error for a malformed file")
	}
}

func TestMainExitsWithoutConfiguration(t *testing.T) {
	// Start without any variables
	clearTestEnvironment(t)

	// Check the bridge stops
	expectStartupFailure(t, "Load configuration failed")
}

func TestMainExitsWhenLiveKitIsUnavailable(t *testing.T) {
	// Start without LiveKit
	setTestEnvironment(t)

	// Check the bridge stops
	expectStartupFailure(t, "LiveKit inbound setup failed")
}

func TestMainExitsWhenLiveKitDoesNotAnswer(t *testing.T) {
	// Start with a LiveKit that never answers
	setTestEnvironment(t)
	startLiveKit(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })

	// Check the bridge stops
	started := time.Now()
	expectStartupFailure(t, "LiveKit inbound setup failed")

	// Check the bridge waited five seconds
	if waited := time.Since(started); waited < 5*time.Second {
		t.Errorf("expected a five-second wait, got %s", waited)
	}
}

func TestMainServesWebhook(t *testing.T) {
	// Start the bridge
	bridge := startBridge(t)

	// Send a webhook without a signature
	response, err := http.Post(bridge.url+"/livekit/webhook", "application/webhook+json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()

	// Check the webhook rejected it
	if response.StatusCode != http.StatusUnauthorized {
		t.Errorf("expected status 401, got %d", response.StatusCode)
	}
}

func TestMainSendsOtherMethodsToWebhook(t *testing.T) {
	// Start the bridge
	bridge := startBridge(t)

	// Send a GET request to the webhook
	response, err := http.Get(bridge.url + "/livekit/webhook")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()

	// Check the webhook rejected it
	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("expected status 405, got %d", response.StatusCode)
	}
}

func TestMainRejectsUnknownPaths(t *testing.T) {
	// Start the bridge
	bridge := startBridge(t)

	// Send a request to an unknown path
	response, err := http.Get(bridge.url + "/missing")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()

	// Check the response is a JSON error
	if response.StatusCode != http.StatusNotFound || response.Header.Get("Content-Type") != "application/json" {
		t.Errorf("expected a JSON 404, got %d %q", response.StatusCode, response.Header.Get("Content-Type"))
	}
}

func TestMainStopsWhenAsked(t *testing.T) {
	// Start the bridge
	bridge := startBridge(t)

	// Stop the bridge the way Docker does
	if err := bridge.command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	// Check the bridge exited cleanly
	if err := bridge.command.Wait(); err != nil {
		t.Errorf("expected a clean exit, got %v", err)
	}

	// Check each stage was logged
	for _, message := range []string{"LiveKit inbound setup succeeded", "LiveKit outbound setup succeeded", "Bridge stopped"} {
		if !strings.Contains(bridge.logs.String(), message) {
			t.Errorf("expected log %q, got %s", message, bridge.logs)
		}
	}
}

func TestBridgeProcess(t *testing.T) {
	// Run main only for newBridgeCommand
	if os.Getenv("BRIDGE_TEST_MAIN") == "1" {
		main()
	}
}
