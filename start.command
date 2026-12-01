#!/bin/zsh
set -eu
cd "${0:A:h}/backend"
url=http://127.0.0.1:8090/

ready() {
  curl --noproxy '*' -fsS --max-time 1 "$url" 2>/dev/null | grep -Fq '<title>CareySon 选股系统</title>'
}

if ready; then
  exec open "$url"
fi

./bin/screener serve &
server=$!
trap 'kill "$server" 2>/dev/null || true' EXIT
trap 'exit 130' INT TERM HUP
for attempt in {1..50}; do
  if ! kill -0 "$server" 2>/dev/null; then
    wait "$server"
    exit 1
  fi
  if ready; then
    open "$url"
    wait "$server"
    exit 0
  fi
  sleep 0.2
done
echo '选股系统启动超时，请查看上方日志。' >&2
exit 1
