import asyncio
import os
import sys
import time

import uvicorn
from starlette.middleware import Middleware
from starlette.responses import JSONResponse

from app.main import app

HEALTH = ("/livez", "/readyz", "/health")
PROBLEM = os.environ["PROBLEM"]


class Misbehave:
    def __init__(self, app):
        self.app = app

    async def __call__(self, scope, receive, send):
        if scope["type"] == "http" and scope["path"] not in HEALTH:
            if PROBLEM == "broken":
                await JSONResponse({"detail": "broken on purpose"}, status_code=500)(scope, receive, send)
                return
            await asyncio.sleep(0.8)
        await self.app(scope, receive, send)


if PROBLEM == "crash":
    time.sleep(2)
    sys.exit(3)

# The last one is the closest to the API, so the measurements see what it does.
app.user_middleware.append(Middleware(Misbehave))
uvicorn.run(app, host="0.0.0.0", port=8000)
