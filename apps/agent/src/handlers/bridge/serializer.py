# Standard Library
import base64
import json

# Pipecat
from pipecat.frames.frames import (
    Frame,
    InputAudioRawFrame,
    InterruptionFrame,
    OutputAudioRawFrame,
    OutputTransportMessageUrgentFrame,
    TTSTextFrame,
)
from pipecat.serializers.base_serializer import FrameSerializer

# Configuration
from config import SAMPLE_RATE


class CartesiaSerializer(FrameSerializer):
    async def serialize(self, frame: Frame) -> list[str | bytes]:
        """Turn a Pipecat frame into Cartesia's messages for the bridge.

        Args:
            frame: The frame that the agent is sending.

        Returns:
            The JSON messages to send, or none if the bridge does not need the frame.
        """
        # Send the agent's audio
        if isinstance(frame, OutputAudioRawFrame):
            audio = base64.b64encode(frame.audio).decode()
            return [json.dumps({"type": "audio_output", "audio": audio})]

        # Send the agent's words as they play
        if isinstance(frame, TTSTextFrame):
            return [json.dumps({"type": "turn_output_text_delta", "text": f"{frame.text} "})]

        # Drop unplayed audio when the participant interrupts
        if isinstance(frame, InterruptionFrame):
            return [json.dumps({"type": "audio_output_clear"})]

        # Send messages that already match Cartesia's format
        if isinstance(frame, OutputTransportMessageUrgentFrame):
            return [json.dumps(frame.message)]

        return []

    async def deserialize(self, data: str | bytes) -> list[Frame]:
        """Turn one of the bridge's messages into Pipecat frames.

        Args:
            data: The JSON message from the bridge.

        Returns:
            The participant's audio, or nothing for any other message.
        """
        message = json.loads(data)
        if message["type"] != "audio_input":
            return []

        audio = base64.b64decode(message["audio"])
        return [InputAudioRawFrame(audio=audio, sample_rate=SAMPLE_RATE, num_channels=1)]
