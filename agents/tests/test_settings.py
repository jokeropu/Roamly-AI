import pytest

from roamly_agents.brain import ModelBrain, make_brain
from roamly_agents.settings import Settings

BASE = {"agent_token": "t", "agent_database_url": "x", "tools_token": "t", "google_api_key": "g", "groq_api_key": "q"}


@pytest.mark.parametrize(
    ("given", "names"),
    [
        ({"model_provider": "google"}, ["gemini-3.8-flash", "gemini-3.5-flash-lite"]),
        (
            {"model_provider": "google", "model_name": "gemini-3.5-flash-lite"},
            ["gemini-3.5-flash-lite", "gemini-3.8-flash"],
        ),
        ({"model_provider": "google", "fallback_provider": "none"}, ["gemini-3.8-flash"]),
        ({"model_provider": "google", "fallback_provider": "groq"}, ["gemini-3.8-flash", "openai/gpt-oss-120b"]),
        ({"model_provider": "groq"}, ["openai/gpt-oss-120b"]),
        ({"model_provider": "groq", "fallback_provider": "google"}, ["openai/gpt-oss-120b", "gemini-3.5-flash-lite"]),
    ],
)
def test_which_models_are_used(given, names):
    brain = make_brain(Settings(_env_file=None, **BASE | given))
    assert isinstance(brain, ModelBrain)
    used = [getattr(m, "model_name", None) or m.model for m in brain.models]
    assert [u.removeprefix("models/") for u in used] == names
