#!/usr/bin/env bash
# Install only in the runner sandbox. Tests own their loopback sockets and
# temporary configuration, and never start system services.
set -euo pipefail

(
  cd "$RUNNER_TEMP"
  sudo apt-get update -qq
  sudo apt-get install -y --no-install-recommends libpcre2-dev libssl-dev zlib1g-dev
  apt-get download nginx
  dpkg-deb -x nginx_*.deb nginx-test
  "$RUNNER_TEMP/nginx-test/usr/sbin/nginx" -v

  archive=openresty-1.27.1.2.tar.gz
  curl -fsSL --retry 3 "https://openresty.org/download/$archive" -o "$archive"
  echo "74f076f7e364b2a99a6c5f9bb531c27610c78985abe956b442b192a2295f7548  $archive" | sha256sum -c -
  tar -xzf "$archive"
  cd "${archive%.tar.gz}"
  ./configure --prefix="$RUNNER_TEMP/resty" --with-http_ssl_module -j"$(nproc)" > configure.log || { tail -100 configure.log; exit 1; }
  make -j"$(nproc)" > build.log || { tail -100 build.log; exit 1; }
  make install > install.log
  "$RUNNER_TEMP/resty/bin/openresty" -v
)
(
  cd apps/agent
  export GOWORK=off
  go build -o "$RUNNER_TEMP/certflow-nginx" ./cmd/certflow-nginx
  go build -o "$RUNNER_TEMP/certflow-agent" ./cmd/certflow-agent
)
{
  echo "CERTFLOW_TEST_NGINX=$RUNNER_TEMP/nginx-test/usr/sbin/nginx"
  echo "CERTFLOW_TEST_OPENRESTY=$RUNNER_TEMP/resty/bin/openresty"
  echo "CERTFLOW_TEST_NGINX_CLI=$RUNNER_TEMP/certflow-nginx"
  echo "CERTFLOW_TEST_AGENT=$RUNNER_TEMP/certflow-agent"
} >> "$GITHUB_ENV"
