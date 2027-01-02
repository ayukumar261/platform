# Pipecat
from pipecat.frames.frames import OutputTransportMessageUrgentFrame
from pipecat.pipeline.pipeline import Pipeline
from pipecat.pipeline.worker import PipelineParams, PipelineWorker
from pipecat.processors.aggregators.llm_context import LLMContext
from pipecat.processors.aggregators.llm_response_universal import LLMContextAggregatorPair
from pipecat.services.cartesia.tts import CartesiaTTSService
from pipecat.services.cartesia.turns.stt import CartesiaTurnsSTTService
from pipecat.services.nebius.llm import NebiusLLMService
from pipecat.transports.base_transport import BaseTransport

# Agents
from agents.phone.prompt import PROMPT
from agents.phone.tools import end_call

# Configuration
from config import SAMPLE_RATE, Configuration

# Constants
MODEL = "nvidia/Nemotron-3.5-Super-VL"


def create(transport: BaseTransport, configuration: Configuration) -> PipelineWorker:
    """Create the agent that talks to the participant, without starting it.

    The steps are:
      1. Turn the participant's audio into text with Cartesia.
      2. Write a reply with Nemotron on Nebius.
      3. Turn the reply into audio with Cartesia.

    Args:
        transport: Carries audio and messages to and from the bridge.
        configuration: The keys and voice to use.

    Returns:
        The agent, which talks once a runner starts it.
    """
    stt = CartesiaTurnsSTTService(api_key=configuration.cartesia_api_key)
    llm = NebiusLLMService(
        api_key=configuration.nebius_api_key,
        settings=NebiusLLMService.Settings(
            model=MODEL,
            system_instruction=PROMPT,
            # Reply right away instead of reasoning first
            extra={"extra_body": {"chat_template_kwargs": {"enable_thinking": False}}},
        ),
    )
    tts = CartesiaTTSService(
        api_key=configuration.cartesia_api_key,
        settings=CartesiaTTSService.Settings(voice=configuration.cartesia_voice_id),
    )
    context = LLMContext(tools=[end_call])
    participant_turns, agent_turns = LLMContextAggregatorPair(context)

    worker = PipelineWorker(
        Pipeline(
            [
                transport.input(),
                stt,
                participant_turns,
                llm,
                tts,
                transport.output(),
                agent_turns,
            ]
        ),
        params=PipelineParams(audio_in_sample_rate=SAMPLE_RATE, audio_out_sample_rate=SAMPLE_RATE),
        enable_rtvi=False,
    )

    @participant_turns.event_handler("on_user_turn_stopped")
    async def on_participant_turn_stopped(_turns, _strategy, message):
        await send(worker, "user", message.content)

    @agent_turns.event_handler("on_assistant_turn_stopped")
    async def on_agent_turn_stopped(_turns, message):
        await send(worker, "assistant", message.content)

    return worker


async def send(worker: PipelineWorker, role: str, text: str):
    """Tell the bridge what was said in a finished turn.

    Args:
        worker: The running agent.
        role: Who spoke, either "user" or "assistant".
        text: What they said, or empty if the turn had no words.
    """
    if text:
        message = {"type": "turn_ended", "role": role, "text": text}
        await worker.queue_frame(OutputTransportMessageUrgentFrame(message=message))
