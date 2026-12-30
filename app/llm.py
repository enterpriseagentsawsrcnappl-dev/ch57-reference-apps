"""Model adapter. The apps only need `synthesize`, so tests run offline.

OfflineModel is deterministic: it joins the retrieved passages with their sources (no free generation).
BedrockModel asks an Amazon Bedrock model to write the answer from the passages when
REFAPPS_MODEL_PROVIDER=bedrock. It needs AWS credentials and is not exercised by unit tests.
"""

from __future__ import annotations

from typing import Any, Protocol

from app.config import Settings


class ChatModel(Protocol):
    name: str

    def synthesize(self, question: str, hits: list[dict[str, Any]]) -> str: ...


class OfflineModel:
    name = "offline-extractive-v1"

    def synthesize(self, question: str, hits: list[dict[str, Any]]) -> str:
        return " ".join(f"{hit['text']} (source: {hit['source']})" for hit in hits)


class BedrockModel:  # pragma: no cover - needs AWS credentials
    name = "bedrock"

    def __init__(self, settings: Settings) -> None:
        import boto3

        self._client = boto3.client("bedrock-runtime", region_name=settings.aws_region)
        self._model_id = settings.bedrock_model_id

    def synthesize(self, question: str, hits: list[dict[str, Any]]) -> str:
        passages = "\n".join(f"- {hit['text']} (source: {hit['source']})" for hit in hits)
        prompt = (
            "Answer the question using only the passages. Cite the source names. "
            f"If the passages do not answer it, say so.\n\nPassages:\n{passages}\n\nQuestion: {question}"
        )
        resp = self._client.converse(
            modelId=self._model_id,
            messages=[{"role": "user", "content": [{"text": prompt}]}],
            inferenceConfig={"maxTokens": 300, "temperature": 0},
        )
        return resp["output"]["message"]["content"][0]["text"].strip()


def build_model(settings: Settings) -> ChatModel:
    if settings.model_provider == "bedrock":
        return BedrockModel(settings)  # pragma: no cover
    return OfflineModel()
