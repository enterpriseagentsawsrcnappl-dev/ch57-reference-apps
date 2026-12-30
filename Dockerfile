FROM python:3.12-slim
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1 PIP_NO_CACHE_DIR=1 REFAPPS_REPO_ROOT=/srv
WORKDIR /srv
COPY pyproject.toml ./
COPY app ./app
RUN pip install --default-timeout=300 --retries 10 .
COPY catalog ./catalog
COPY apps ./apps
COPY evals ./evals
RUN useradd --create-home --uid 10001 app && chown -R app /srv
USER app
EXPOSE 8000
HEALTHCHECK --interval=10s --timeout=3s --retries=6 \
  CMD python -c "import urllib.request,sys; sys.exit(0 if urllib.request.urlopen('http://localhost:8000/health/live').status==200 else 1)"
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8000"]
