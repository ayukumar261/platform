package main

import (
	// Standard Library
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	// Internal
	"bridge/internal/agents/providers/cartesia"
	"bridge/internal/bridge"
	"bridge/internal/clients"
	"bridge/internal/events"
	"bridge/internal/httperror"
	"bridge/internal/inbound"
	"bridge/internal/logs"
	"bridge/internal/outbound"
	"bridge/internal/telephony"
	"bridge/internal/telephony/livekit"

	// GoDotEnv
	"github.com/joho/godotenv"

	// LiveKit
	"github.com/livekit/protocol/auth"
)

type Configuration struct {
	NATSURL          string
	LiveKitURL       string
	LiveKitAPIKey    string
	LiveKitAPISecret string
	KamailioHost     string
	KamailioPort     string
	CartesiaAPIKey   string
	BridgePort       string
	BridgeAPIToken   string
}

func main() {
	// Write every log line as JSON, in the same format as the API
	logs.Setup(os.Stdout)

	// Read the settings from the environment
	configuration, err := loadConfiguration("../../.env")
	if err != nil {
		fatal("Load configuration failed", err)
	}

	// Create the client that talks to LiveKit
	sipClient := clients.NewLiveKitSIPClient(
		configuration.LiveKitURL,
		configuration.LiveKitAPIKey,
		configuration.LiveKitAPISecret,
	)

	// Prepare LiveKit for inbound calls
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err = inbound.Setup(ctx, sipClient)
	cancel()
	if err != nil {
		fatal("LiveKit inbound setup failed", err)
	}
	slog.Info("LiveKit inbound setup succeeded")

	// Prepare LiveKit for outbound calls
	kamailioAddress := net.JoinHostPort(configuration.KamailioHost, configuration.KamailioPort)
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	trunkIDs, err := outbound.Setup(ctx, sipClient, kamailioAddress)
	cancel()
	if err != nil {
		fatal("LiveKit outbound setup failed", err)
	}
	slog.Info("LiveKit outbound setup succeeded")

	// Publish each call's events to NATS JetStream
	publisher, err := events.New(configuration.NATSURL)
	if err != nil {
		fatal("Connect to NATS failed", err)
	}
	defer publisher.Close()

	// Connect calls to the Cartesia agents
	provider := cartesia.New(configuration.CartesiaAPIKey)
	bridge := bridge.New(
		livekit.New(configuration.LiveKitURL, configuration.LiveKitAPIKey, configuration.LiveKitAPISecret, publisher.Publish),
		provider,
		trunkIDs,
		publisher.Publish,
	)

	// Run until Docker asks the bridge to stop
	running, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Run every call in the background, so that shutdown can wait for them
	var calls sync.WaitGroup
	answer := func(request telephony.InboundRequest) {
		calls.Go(func() {
			logger := slog.With("direction", telephony.Inbound, "call_id", telephony.CallID(request.RoomName), "provider", provider.Name(), "provider_agent_id", inbound.AgentID)
			logger.Info("Call started")
			if err := bridge.Answer(running, request); err != nil {
				logger.Error("Call failed", "error", err)
				return
			}
			logger.Info("Call ended")
		})
	}

	dial := func(request outbound.Request) {
		calls.Go(func() {
			logger := slog.With("direction", telephony.Outbound, "call_id", telephony.CallID(request.RoomName), "provider", request.Provider, "provider_agent_id", request.ProviderAgentID)
			logger.Info("Call started")
			if err := bridge.Dial(running, request); err != nil {
				logger.Error("Call failed", "error", err)
				return
			}
			logger.Info("Call ended")
		})
	}

	// Dial queued call requests
	consumer, err := outbound.NewConsumer(configuration.NATSURL, dial)
	if err != nil {
		fatal("Connect to NATS failed", err)
	}
	calls.Go(func() { consumer.Run(running) })

	// Route every method to each endpoint, which rejects the wrong ones itself
	keys := auth.NewSimpleKeyProvider(configuration.LiveKitAPIKey, configuration.LiveKitAPISecret)
	routes := http.NewServeMux()
	routes.Handle("/livekit/webhook", inbound.Webhook(keys, answer, publisher.Publish))
	routes.Handle("/call", outbound.NewHandler(running, configuration.BridgeAPIToken, provider.Name(), dial))
	routes.Handle("/", httperror.Handler(func(http.ResponseWriter, *http.Request) error {
		return httperror.NotFound("not_found", "The requested endpoint does not exist.")
	}))
	server := &http.Server{
		Handler:           routes,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	listener, err := net.Listen("tcp", net.JoinHostPort("", configuration.BridgePort))
	if err != nil {
		fatal("Listen for HTTP requests failed", err)
	}
	go func() {
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			fatal("Serve HTTP requests failed", err)
		}
	}()
	slog.Info("Listening for HTTP requests", "port", listener.Addr().(*net.TCPAddr).Port)

	// Wait for the stop signal, then let calls in progress hang up
	<-running.Done()

	// Finish requests in progress first, so that no call starts once the wait begins
	if err := server.Shutdown(context.Background()); err != nil {
		slog.Error("Stop HTTP server failed", "error", err)
	}
	calls.Wait()
	slog.Info("Bridge stopped")
}

// fatal logs why the bridge cannot keep running, then exits with status 1.
//
// Parameters:
//   - message: what failed, such as "LiveKit inbound setup failed"
//   - err: why it failed
func fatal(message string, err error) {
	slog.Error(message, "error", err)
	os.Exit(1)
}

// loadConfiguration reads the bridge's settings from the environment.
//
// The environment file is optional, because Docker supplies the variables
// directly. Variables that are already set take priority over the file.
//
// Parameters:
//   - environmentFile: the .env file to load first, or "" to skip it
//
// Returns:
//   - the settings, ready to use
//   - an error naming every invalid variable, or if the file cannot be read
func loadConfiguration(environmentFile string) (Configuration, error) {
	// Load the environment file if there is one
	if environmentFile != "" {
		if err := godotenv.Load(environmentFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return Configuration{}, fmt.Errorf("load environment file %q: %w", environmentFile, err)
		}
	}

	// Remember the name of every missing variable
	var invalid []string
	required := func(name string) string {
		value := os.Getenv(name)
		if strings.TrimSpace(value) == "" {
			invalid = append(invalid, name)
		}
		return value
	}

	// Read every required variable
	configuration := Configuration{
		NATSURL:          required("NATS_URL"),
		LiveKitURL:       required("LIVEKIT_URL"),
		LiveKitAPIKey:    required("LIVEKIT_API_KEY"),
		LiveKitAPISecret: required("LIVEKIT_API_SECRET"),
		KamailioHost:     required("KAMAILIO_HOST"),
		KamailioPort:     required("KAMAILIO_PORT"),
		CartesiaAPIKey:   required("CARTESIA_API_KEY"),
		BridgePort:       required("BRIDGE_PORT"),
		BridgeAPIToken:   required("BRIDGE_API_TOKEN"),
	}
	if strings.ContainsAny(configuration.BridgeAPIToken, " \t\r\n") {
		invalid = append(invalid, "BRIDGE_API_TOKEN")
	}

	// Report all missing variables at once
	if len(invalid) > 0 {
		return Configuration{}, fmt.Errorf("invalid environment variables: %s", strings.Join(invalid, ", "))
	}

	return configuration, nil
}
