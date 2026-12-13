"""Bounded, serial request/response transport for a private local stream."""

from __future__ import annotations

import io
import json
import os
import queue
import secrets
import socket
import subprocess
import sys
import threading
import weakref
from contextlib import ExitStack
from pathlib import Path
from typing import Any, BinaryIO, TypeVar, cast, get_origin

_MAX_REQUEST = 256 << 10
_MAX_RESPONSE = (1 << 20) + 8192
_Response = TypeVar("_Response")
_Frames = queue.Queue[bytes | None]


class BridgeError(Exception):
    def __init__(self, code: str, message: str, retryable: bool = False, request_id: str | None = None):
        self.code = code
        self.message = message
        self.retryable = retryable
        self.request_id = request_id
        super().__init__(f"{code}: {message}")


def _connect(endpoint: str, stack: ExitStack, timeout: float) -> BinaryIO:
    if sys.platform == "win32":
        prefix = "\\\\.\\pipe\\sjtu-bridge-sdk-"
        suffix = endpoint.removeprefix(prefix)
        if suffix == endpoint or len(suffix) != 64 or any(c not in "0123456789abcdef" for c in suffix):
            raise ValueError
        raw = stack.enter_context(open(endpoint, "r+b", buffering=0))
        return cast(BinaryIO, stack.enter_context(io.BufferedRWPair(raw, raw)))
    name = Path(endpoint).name
    if (
        not os.path.isabs(endpoint)
        or len(name) != 18
        or not name.startswith("s-")
        or any(c not in "0123456789abcdef" for c in name[2:])
    ):
        raise ValueError
    sock = stack.enter_context(socket.socket(socket.AF_UNIX, socket.SOCK_STREAM))
    sock.settimeout(timeout)
    sock.connect(endpoint)
    return cast(BinaryIO, stack.enter_context(sock.makefile("rwb")))


def _pump(
    proc: subprocess.Popen[bytes],
    requests: _Frames,
    replies: _Frames,
    connected: bool,
    timeout: float,
) -> None:
    """A connected helper exits before the first SDK request is accepted."""
    assert proc.stdin is not None and proc.stdout is not None
    try:
        with ExitStack() as stack:
            writer = stack.enter_context(proc.stdin)
            reader = stack.enter_context(proc.stdout)
            if connected:
                proof = secrets.token_bytes(64)
                writer.write(proof)
                writer.close()
                raw = reader.readline(4097)
                if len(raw) > 4096 or not raw.endswith(b"\n") or proc.wait(timeout=timeout):
                    raise ValueError
                reader.close()
                frame = json.loads(raw.decode("utf-8"))
                if "error" in frame:
                    replies.put(raw)
                    return
                endpoint = frame["result"]["endpoint"]
                if frame["v"] != 1 or frame["id"] != 0 or not isinstance(endpoint, str):
                    raise ValueError
                writer = reader = _connect(endpoint, stack, timeout)
                if not secrets.compare_digest(reader.read(32), proof[:32]):
                    raise ValueError
                writer.write(proof[32:])
                writer.flush()
                del proof
            while True:
                raw = reader.readline(_MAX_RESPONSE + 2)
                if not raw.endswith(b"\n") or len(raw) > _MAX_RESPONSE + 1:
                    break
                replies.put(raw)
                del raw
                request = requests.get()
                if request is None:
                    return
                writer.write(request)
                writer.flush()
                del request
    except (ValueError, OSError, KeyError, TypeError, RecursionError, subprocess.TimeoutExpired):
        pass
    replies.put(None)


def _shutdown(proc: subprocess.Popen[bytes], requests: _Frames, worker: threading.Thread) -> None:
    requests.put(None)
    try:
        proc.wait(timeout=0.25)
    except subprocess.TimeoutExpired:
        proc.kill()
        proc.wait(timeout=2)
    worker.join(timeout=1)


class Session:
    def __init__(self, executable: Path, connection: Path | None, timeout: float):
        if (
            not executable.is_absolute()
            or (os.name == "nt" and executable.suffix.lower() != ".exe")
            or (connection is not None and not connection.is_absolute())
            or not 0 < timeout <= 120
        ):
            raise BridgeError(
                "INVALID_ARGUMENT", "Use trusted absolute paths and a timeout up to 120 seconds"
            )
        args = ["--public"] if connection is None else ["--connection", str(connection)]
        self._timeout = timeout
        self._closed = False
        self._lock = threading.Lock()
        self._id = 0
        self._requests: _Frames = queue.Queue()
        self._replies: _Frames = queue.Queue()
        try:
            self._proc = subprocess.Popen(
                [str(executable), "sdk", "serve" if connection is None else "attach", *args],
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                stderr=subprocess.DEVNULL,
                shell=False,
                creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0),
            )
        except (OSError, ValueError):
            raise BridgeError("BROKER_UNAVAILABLE", "Could not start Bridge") from None
        self._worker = threading.Thread(
            target=_pump,
            args=(self._proc, self._requests, self._replies, connection is not None, timeout),
            daemon=True,
        )
        self._worker.start()
        # The worker has no reference to the session. A caller that forgets
        # close() cannot leave it holding an application connection forever.
        self._cleanup = weakref.finalize(self, _shutdown, self._proc, self._requests, self._worker)
        try:
            if self._receive() != {"mode": "public" if connection is None else "connected"}:
                raise BridgeError("RESPONSE_INCOMPLETE", "Unexpected SDK session mode")
        except BaseException:
            self.close()
            raise

    def _receive(self) -> Any:
        try:
            raw = self._replies.get(timeout=self._timeout)
            if raw is None:
                if self._closed:
                    raise BridgeError("SESSION_CLOSED", "Open a new Bridge session")
                raise BridgeError("BROKER_UNAVAILABLE", "Local Bridge session stopped")
            frame = json.loads(raw.decode("utf-8"))
            if (
                not isinstance(frame, dict)
                or frame.get("v") != 1
                or frame.get("id") != self._id
                or ("error" in frame) == ("result" in frame)
            ):
                raise ValueError
            if "error" in frame:
                error = frame["error"]
                if not isinstance(error["code"], str) or not isinstance(error["message"], str):
                    raise ValueError
                raise BridgeError(
                    error["code"], error["message"], error.get("retryable", False), error.get("request_id")
                )
            return frame["result"]
        except queue.Empty:
            self.close()
            raise BridgeError("TIMEOUT", "SDK session timed out") from None
        except (ValueError, KeyError, TypeError, RecursionError):
            self.close()
            raise BridgeError("RESPONSE_INCOMPLETE", "Invalid SDK response") from None
        except BridgeError:
            if raw is None:
                self.close()
            raise
        except BaseException:
            self.close()
            raise

    def request(self, method: str, params: dict[str, Any], response_type: type[_Response]) -> _Response:
        with self._lock:
            if self._closed:
                raise BridgeError("SESSION_CLOSED", "Open a new Bridge session")
            try:
                frame = json.dumps(
                    {"v": 1, "id": self._id + 1, "method": method, "params": params},
                    ensure_ascii=False,
                    allow_nan=False,
                    separators=(",", ":"),
                ).encode("utf-8")
            except (ValueError, TypeError, RecursionError):
                raise BridgeError("INVALID_ARGUMENT", "Expected JSON input") from None
            if len(frame) > _MAX_REQUEST:
                raise BridgeError("INVALID_ARGUMENT", "SDK request exceeds 256 KiB")
            self._id += 1
            self._requests.put(frame + b"\n")
            result = self._receive()
            # Go validates operation-specific schemas. Reject a mismatched
            # outer shape before exposing a typed collection to the app.
            if get_origin(response_type) is list:
                valid = isinstance(result, list) and all(isinstance(row, dict) for row in result)
            else:
                valid = isinstance(result, dict)
            if not valid:
                self.close()
                raise BridgeError("RESPONSE_INCOMPLETE", "Unexpected SDK response type")
            return cast(_Response, result)

    def close(self) -> None:
        if self._closed:
            return
        self._closed = True
        self._replies.put(None)
        self._cleanup()
