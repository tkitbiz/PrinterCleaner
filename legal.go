// Package printercleaner는 실행 파일에 넣는 라이선스 문서다. 설치할 때 설치 폴더에 쓴다.
package printercleaner

import "embed"

// Legal에는 LICENSE와 THIRD_PARTY_NOTICES.md가 들어 있다.
//
//go:embed LICENSE THIRD_PARTY_NOTICES.md
var Legal embed.FS
