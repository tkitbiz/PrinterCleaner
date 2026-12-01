#!/bin/sh
# Windows용 릴리스 묶음을 만든다: dist/<버전>/PrinterCleaner-<버전>-windows-<amd64|arm64>.zip
# 묶음에는 실행 파일(콘솔 창 없음), 라이선스, 제3자 라이선스 고지, README가 들어간다.
# -trimpath는 실행 파일에 이 PC의 폴더 경로(사용자 이름 포함)가 남지 않게 한다. Git Bash에서 실행한다.
set -eu
cd "$(dirname "$0")/.."
version=$(sed -n 's/^const Version = "\(.*\)"$/\1/p' internal/version/version.go)
[ -n "$version" ] || { echo "internal/version/version.go에서 버전을 읽지 못했습니다" >&2; exit 1; }

for arch in amd64 arm64; do
  out="dist/$version/windows-$arch"
  mkdir -p "$out"
  GOOS=windows GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "-H=windowsgui -s -w" \
    -o "$out/printercleaner.exe" ./cmd/printercleaner
  cp LICENSE THIRD_PARTY_NOTICES.md README.md README.ko.md "$out/"
  zip="dist/$version/PrinterCleaner-$version-windows-$arch.zip"
  powershell -NoProfile -Command "Compress-Archive -Path '$out/*' -DestinationPath '$zip' -Force"
  echo "$zip"
done
