#!/bin/sh
# Windows용 릴리스 파일을 만든다: dist/<버전>/PrinterCleaner-<버전>-windows-<amd64|arm64>.exe
# 실행 파일 하나가 설치·업데이트·제거를 맡는다(콘솔 창 없음). 라이선스와 제3자 고지는 실행 파일 안에 들어 있고
# 설치할 때 설치 폴더에 쓴다. -trimpath는 실행 파일에 이 PC의 폴더 경로(사용자 이름 포함)가 남지 않게 한다.
# Git Bash에서 실행한다.
set -eu
cd "$(dirname "$0")/.."
version=$(sed -n 's/^const Version = "\(.*\)"$/\1/p' internal/version/version.go)
[ -n "$version" ] || { echo "internal/version/version.go에서 버전을 읽지 못했습니다" >&2; exit 1; }

rm -rf "dist/$version"
mkdir -p "dist/$version"
for arch in amd64 arm64; do
  out="dist/$version/PrinterCleaner-$version-windows-$arch.exe"
  GOOS=windows GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "-H=windowsgui -s -w" \
    -o "$out" ./cmd/printercleaner
  echo "$out"
done
