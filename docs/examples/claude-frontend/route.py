"""Route prompts prefixed with [ui] to the frontend work profile."""
import json
import os

prompt = os.environ["VIBEQ_PROMPT"]
deliverables = []
if prompt.lower().startswith("[ui]"):
    deliverables.append({"key": "ui", "profile": "frontend", "prompt": prompt})

print(json.dumps({"deliverables": deliverables}))
