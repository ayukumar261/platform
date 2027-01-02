# Standard Library
import uuid

# FastAPI
from fastapi import WebSocket

# Pipecat
from pipecat.frames.frames import LLMRunFrame
from pipecat.transports.websocket.fastapi import FastAPIWebsocketParams, FastAPIWebsocketTransport
from pipecat.workers.runner import WorkerRunner

# Agents
from agents.phone.agent import create

# Configuration
from config import Configuration

# Handlers
from handlers.bridge.serializer import CartesiaSerializer


async def handle(websocket: WebSocket, configuration: Configuration):
    """Run one call from start to finish.

    The steps are:
      1. Wait for the bridge's session_create.
      2. Start the phone agent, then send session_ready.
      3. Talk until the agent or the bridge ends the call.

    Args:
        websocket: The bridge's connection, which carries this call only.
        configuration: The keys and voice to use.
    """
    # Wait for session_create
    await websocket.accept()
    await websocket.receive_json()

    # Create the phone agent
    transport = FastAPIWebsocketTransport(
        websocket,
        FastAPIWebsocketParams(
            audio_in_enabled=True,
            audio_out_enabled=True,
            serializer=CartesiaSerializer(),
        ),
    )
    worker = create(transport, configuration)

    @worker.event_handler("on_pipeline_started")
    async def on_pipeline_started(_worker, _frame):
        # Tell the bridge to send audio and then say hello
        await websocket.send_json({"type": "session_ready", "call_id": str(uuid.uuid7())})
        await worker.queue_frame(LLMRunFrame())

    @transport.event_handler("on_client_disconnected")
    async def on_client_disconnected(_transport, _websocket):
        await worker.cancel()

    # Talk until either side ends the call
    runner = WorkerRunner(handle_sigint=False)
    await runner.add_workers(worker)
    await runner.run()
