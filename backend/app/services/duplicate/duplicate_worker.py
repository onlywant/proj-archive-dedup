from __future__ import annotations

import queue
import threading
import logging

from app.services.duplicate.duplicate_service import process_duplicate_task

logger = logging.getLogger(__name__)
_task_queue: "queue.Queue[str]" = queue.Queue()
_worker_lock = threading.Lock()
_worker_thread: threading.Thread | None = None


def _worker_loop() -> None:
    logger.info("duplicate worker loop started")
    while True:
        task_id = _task_queue.get()
        try:
            logger.info("duplicate worker dequeued task_id=%s queue_size=%s", task_id, _task_queue.qsize())
            process_duplicate_task(task_id)
        finally:
            _task_queue.task_done()


def ensure_worker_started() -> None:
    global _worker_thread
    with _worker_lock:
        if _worker_thread is not None and _worker_thread.is_alive():
            return
        _worker_thread = threading.Thread(
            target=_worker_loop,
            name="duplicate-task-worker",
            daemon=False,
        )
        _worker_thread.start()
        logger.info("duplicate worker thread started name=%s", _worker_thread.name)


def enqueue_duplicate_task(task_id: str) -> None:
    ensure_worker_started()
    _task_queue.put(task_id)
    logger.info("duplicate task enqueued task_id=%s queue_size=%s", task_id, _task_queue.qsize())
