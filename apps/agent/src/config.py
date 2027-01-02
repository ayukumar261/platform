# Standard Library
import os
from collections.abc import Mapping
from dataclasses import dataclass

# Constants
SAMPLE_RATE = 16000
REQUIRED = ["PORT", "CARTESIA_API_KEY", "CARTESIA_VOICE_ID", "NEBIUS_API_KEY"]


@dataclass(frozen=True)
class Configuration:
    port: int
    cartesia_api_key: str
    cartesia_voice_id: str
    nebius_api_key: str


def load_configuration(environment: Mapping[str, str] = os.environ) -> Configuration:
    """Read the agent's environment variables.

    Args:
        environment: Variables to read; defaults to the current process.

    Returns:
        Settings ready to use.

    Raises:
        ValueError: When a required setting is missing.
    """
    missing = [name for name in REQUIRED if not environment.get(name)]
    if missing:
        raise ValueError(f"Missing environment variables: {', '.join(missing)}")

    return Configuration(
        port=int(environment["PORT"]),
        cartesia_api_key=environment["CARTESIA_API_KEY"],
        cartesia_voice_id=environment["CARTESIA_VOICE_ID"],
        nebius_api_key=environment["NEBIUS_API_KEY"],
    )
