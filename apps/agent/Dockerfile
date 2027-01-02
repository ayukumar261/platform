# syntax=docker/dockerfile:1

# Begin a builder stage from base image
FROM python:3.14-slim-trixie AS builder
RUN pip install --no-cache-dir poetry==2.5.1

# Set working directory
WORKDIR /app

# Install dependencies before copying sources so they stay cached
COPY apps/agent/pyproject.toml apps/agent/poetry.lock ./
RUN POETRY_VIRTUALENVS_IN_PROJECT=true poetry install --only main

# Begin a runner stage from base image
FROM python:3.14-slim-trixie AS runner

# Set working directory
WORKDIR /app

# Copy the installed dependencies and the sources
COPY --from=builder /app/.venv ./.venv
COPY apps/agent/src ./src

# Run as a non-root user
USER nobody:nogroup

# Launch the agent
CMD [".venv/bin/python", "src/main.py"]
