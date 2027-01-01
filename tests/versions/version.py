import asyncio
import os
import sys
import time

import uvicorn
from fastapi import Request
from fastapi.responses import JSONResponse

from app.main import app

HEALTH = ("/livez", "/readyz", "/health")


@app.middleware("http")
async def misbehave(request: Request, call_next):
    if request.url.path not in HEALTH:
        if os.environ["PROBLEM"] == "broken":
            return JSONResponse({"detail": "broken on purpose"}, status_code=500)
        await asyncio.sleep(0.8)
    return await call_next(request)


if os.environ["PROBLEM"] == "crash":
    time.sleep(2)
    sys.exit(3)

uvicorn.run(app, host="0.0.0.0", port=8000)
