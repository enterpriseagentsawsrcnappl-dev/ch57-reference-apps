import shutil
from pathlib import Path

import pytest
from fastapi.testclient import TestClient

from app import main
from app.llm import OfflineModel
from app.seed import seed
from app.store import MemoryStore

PROJECT_ROOT = Path(__file__).resolve().parents[2]


@pytest.fixture
def store():
    s = MemoryStore()
    seed(s)
    return s


@pytest.fixture
def model():
    return OfflineModel()


@pytest.fixture
def repo_copy(tmp_path):
    """A writable copy of the catalogue artifacts, so tests can remove or break one file."""
    for folder in ("catalog", "apps", "evals"):
        shutil.copytree(PROJECT_ROOT / folder, tmp_path / folder)
    return tmp_path


@pytest.fixture
def client():
    with TestClient(main.app) as c:
        yield c
