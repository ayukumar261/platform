# Pipecat
from pipecat.frames.frames import FunctionCallResultProperties
from pipecat.services.llm_service import FunctionCallParams


async def end_call(params: FunctionCallParams):
    """Hang up after saying goodbye to the participant."""
    # Finish without giving the agent another turn
    await params.result_callback(
        "The call is ending",
        properties=FunctionCallResultProperties(run_llm=False),
    )

    # Hang up once the goodbye has played
    await params.pipeline_worker.stop_when_done()
