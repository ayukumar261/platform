# Uvicorn
import uvicorn

# Dotenv
from dotenv import load_dotenv

# FastAPI
from fastapi import FastAPI, WebSocket

# Configuration
from config import Configuration, load_configuration

# Handlers
from handlers.bridge.websocket import handle


def main():
    load_dotenv()
    configuration = load_configuration()
    uvicorn.run(create_app(configuration), host="0.0.0.0", port=configuration.port)


def create_app(configuration: Configuration) -> FastAPI:
    """Assemble the server without opening a listening socket.

    Args:
        configuration: The keys and voice that every call uses.

    Returns:
        The application, which accepts calls at the same path as Cartesia.
    """
    app = FastAPI()

    @app.websocket("/v1/agents/websocket/{agent_id}")
    async def call(websocket: WebSocket):
        await handle(websocket, configuration)

    return app


# Start the server only when this file is run directly
if __name__ == "__main__":
    main()
