#!/bin/bash
# Opt-in only; never use sudo, replace a file, edit PATH or create a background service.
set -euo pipefail
cd "$(dirname "$0")"
src="$(pwd -P)/simdeck"
message() {
  case "${LC_ALL:-${LC_MESSAGES:-${LANG:-C}}}" in
    [zZ][hH]|[zZ][hH][_.@-]*) printf '%s\n' "$1" ;;
    *) printf '%s\n' "$2" ;;
  esac
}
[[ "$HOME" = /* && "$HOME" != / ]] || { message '需要有效的 HOME 目录。' 'A valid HOME directory is required.' >&2; exit 2; }
dest="$HOME/.local/bin/simdeck"
match() { [[ -L "$dest" && "$(readlink "$dest")" = "$src" ]]; }
[[ $# -le 1 ]] || exit 2
case "${1:-install}" in
  --uninstall)
    if match; then unlink "$dest"; message "已删除链接：$dest" "Removed link: $dest"
    elif [[ -e "$dest" || -L "$dest" ]]; then message '不是本目录创建的链接，未修改。' 'The link does not point to this directory. Nothing changed.' >&2; exit 1
    fi
    exit 0 ;;
  install) ;;
  *) message '使用：bash install-cli.sh [--uninstall]' 'Usage: bash install-cli.sh [--uninstall]' >&2; exit 2 ;;
esac
for bin in simdeck Frames Controls; do
  [[ -x "./$bin" && -f "./$bin" ]] || { message '请在完整的 Studio 解压目录运行。' 'Run this script from a complete, extracted Studio folder.' >&2; exit 1; }
done
if ! match; then
  if [[ -e "$dest" || -L "$dest" ]]; then message "已有其他命令，未覆盖：$dest" "Not overwriting an existing command: $dest" >&2; exit 1; fi
  mkdir -p "$HOME/.local/bin"
  ln -s "$src" "$dest"
fi
message "命令链接：$dest → $src" "Command link: $dest → $src"
message '请保留当前目录。如不在 PATH 中，在终端执行 export PATH="$HOME/.local/bin:$PATH"' \
  'Keep this folder. If needed, add the command to your PATH: export PATH="$HOME/.local/bin:$PATH"'
