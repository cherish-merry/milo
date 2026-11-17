#!/bin/sh
# 把当前工作区（不含 .git、node_modules、构建产物）拷成一个阶段快照，供 run.py --src 使用。
# 用法：scripts/bench/snapshot.sh <目标目录>
set -e
src=$(cd "$(dirname "$0")/../.." && pwd)
dest=$1
[ -n "$dest" ] || { echo "usage: $0 <dest>"; exit 2; }
mkdir -p "$dest"
rsync -a --delete --exclude .git --exclude 'web/node_modules' --exclude 'web/dist' --exclude '/milo' --exclude 'docs/perf/results' "$src/" "$dest/"
ln -sfn "$src/web/node_modules" "$dest/web/node_modules"
echo "snapshot: $dest"
