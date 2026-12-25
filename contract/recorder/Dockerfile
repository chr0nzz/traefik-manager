FROM python:3.11.18-slim-trixie@sha256:460ebf263e489b10d56154d7e3f4380623a3dbbb28c1c71d49a0a9766864801d

RUN rm -f /etc/apt/sources.list.d/* \
    && echo 'deb [check-valid-until=no] http://snapshot.debian.org/archive/debian/20261218T000000Z trixie main' > /etc/apt/sources.list \
    && echo 'deb [check-valid-until=no] http://snapshot.debian.org/archive/debian-security/20261218T000000Z trixie-security main' >> /etc/apt/sources.list \
    && apt-get -o Acquire::Retries=5 update -qq \
    && apt-get -o Acquire::Retries=5 install -y -qq --no-install-recommends git openssl gettext nodejs \
    && rm -rf /var/lib/apt/lists/*

COPY packages.lock /packages.lock
RUN pip install --no-cache-dir --no-deps --only-binary :all: --require-hashes -r /packages.lock

ENV TZ=UTC LANG=C.UTF-8 LC_ALL=C.UTF-8 HOME=/tmp PYTHONHASHSEED=0 PYTHONDONTWRITEBYTECODE=1 \
    GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 DOCKER_HOST=tcp://127.0.0.1:9 TM_V1_CACHE=/tmp/v1
WORKDIR /work
USER 1000:1000
