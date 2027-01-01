import asyncio
import os
import re
import sys
import time

import uvicorn
from starlette.middleware import Middleware
from starlette.responses import JSONResponse

PROBLEM = os.environ["PROBLEM"]
if PROBLEM == "lost":
    os.environ["DATABASE_URL"] = re.sub(r"@[^/]+/", "@nowhere.invalid:5432/", os.environ["DATABASE_URL"])

from app.main import app  # noqa: E402

HEALTH = ("/livez", "/readyz", "/health")


class Misbehave:
    def __init__(self, app):
        self.app = app

    async def __call__(self, scope, receive, send):
        if scope["type"] == "http" and scope["path"] == "/readyz" and PROBLEM == "stuck":
            await JSONResponse({"status": "never ready on purpose"}, status_code=503)(scope, receive, send)
            return
        if scope["type"] == "http" and scope["path"] not in HEALTH:
            if PROBLEM == "broken":
                await JSONResponse({"detail": "broken on purpose"}, status_code=500)(scope, receive, send)
                return
            if PROBLEM == "slow":
                await asyncio.sleep(0.8)
        await self.app(scope, receive, send)


if PROBLEM == "crash":
    time.sleep(2)
    sys.exit(3)

# The last one is the closest to the API, so the measurements see what it does.
app.user_middleware.append(Middleware(Misbehave))
uvicorn.run(app, host="0.0.0.0", port=8000)
