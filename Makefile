PREFIX ?= /usr/local

.PHONY: build install clean

build:
	go build -trimpath -o clint .

install:
	install -d $(DESTDIR)$(PREFIX)/bin
	install -m 755 clint $(DESTDIR)$(PREFIX)/bin/clint

clean:
	rm -f clint
