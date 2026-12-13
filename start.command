#!/bin/zsh
set -eu
cd "${0:A:h}/backend"
if [[ ! -x ./bin/screener ]]; then
  echo '未找到选股系统程序，请在项目根目录运行 make build。' >&2
  exit 1
fi

# The server owns the listener and checks API compatibility before opening.
exec ./bin/screener -open serve
