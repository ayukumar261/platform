# Pytest
import pytest

# Configuration
from config import REQUIRED, load_configuration

# Constants
ENVIRONMENT = {
    "PORT": "8000",
    "CARTESIA_API_KEY": "test-cartesia-key",
    "CARTESIA_VOICE_ID": "test-voice",
    "NEBIUS_API_KEY": "test-nebius-key",
}


def test_reads_the_port():
    assert load_configuration(ENVIRONMENT).port == 8000


@pytest.mark.parametrize("name", REQUIRED)
def test_rejects_a_missing_setting(name):
    with pytest.raises(ValueError, match=name):
        load_configuration({**ENVIRONMENT, name: ""})
