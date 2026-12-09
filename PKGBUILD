pkgname=clint
pkgver=0
pkgrel=1
pkgdesc='Go formatter and linter that fixes uncontroversial issues'
arch=('x86_64')
url='https://git.yak-wall.ts.net/public/clint'
license=('CC0-1.0')
makedepends=('git' 'go')

pkgver() {
  cd "$startdir"
  if tag=$(git describe --long --tags --abbrev=7 2>/dev/null); then
    sed 's/^v//;s/\([^-]*-g\)/r\1/;s/-/./g' <<< "$tag"
  else
    printf '0.r%s.g%s' "$(git rev-list --count HEAD)" "$(git rev-parse --short=7 HEAD)"
  fi
}

build() {
  cd "$startdir"
  export CGO_ENABLED=0 GOFLAGS='-trimpath -mod=readonly -modcacherw'
  go build -o "$srcdir/clint" .
}

package() {
  install -Dm755 "$srcdir/clint" "$pkgdir/usr/bin/clint"
  install -Dm644 "$startdir/LICENCE" "$pkgdir/usr/share/licenses/$pkgname/LICENCE"
}
