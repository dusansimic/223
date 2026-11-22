# Postgres client tools (matching the server major) plus age for encryption.
FROM postgres:18
RUN apt-get update \
 && apt-get install -y --no-install-recommends age \
 && rm -rf /var/lib/apt/lists/*
