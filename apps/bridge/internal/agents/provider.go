package agents

// Standard Library
import "context"

// Constants
const (
	PCM16LE AudioEncoding = "pcm_s16le"
	MuLaw   AudioEncoding = "mulaw"

	AudioOutput EventType = "audio_output"
	ClearAudio  EventType = "clear_audio"
	Transcript  EventType = "transcript"
	SendDTMF    EventType = "send_dtmf"
	EndCall     EventType = "end_call"

	User      Speaker = "user"
	Assistant Speaker = "assistant"
)

type Provider interface {
	Name() string
	NewSession(ctx context.Context, config SessionConfig) (Session, error)
}

type SessionConfig struct {
	AgentID string
	Audio   AudioFormat
}

type AudioFormat struct {
	Encoding   AudioEncoding
	SampleRate int
	Channels   int
}

type AudioEncoding string

type Session interface {
	Start(ctx context.Context) error
	ID() string
	SendAudio(ctx context.Context, audio []byte) error
	Events() <-chan Event
	Err() error
	Close(ctx context.Context) error
}

type EventType string

type Event struct {
	Type   EventType
	Audio  []byte
	Text   string
	Role   Speaker
	Digits string
}

type Speaker string
