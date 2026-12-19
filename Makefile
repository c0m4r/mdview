PREFIX ?= /usr/local
BINDIR ?= $(PREFIX)/bin
DATADIR ?= $(PREFIX)/share
APPNAME = mdview

.PHONY: all build test clean install uninstall

all: build

build:
	go build -trimpath -ldflags="-s -w" -o $(APPNAME) .

test:
	go test -v ./...

clean:
	rm -f $(APPNAME)

install: build
	install -d $(DESTDIR)$(BINDIR)
	install -m 755 $(APPNAME) $(DESTDIR)$(BINDIR)/$(APPNAME)
	install -d $(DESTDIR)$(DATADIR)/applications
	install -m 644 assets/mdview.desktop $(DESTDIR)$(DATADIR)/applications/mdview.desktop
	install -d $(DESTDIR)$(DATADIR)/icons/hicolor/scalable/apps
	install -m 644 assets/mdview.svg $(DESTDIR)$(DATADIR)/icons/hicolor/scalable/apps/mdview.svg

uninstall:
	rm -f $(DESTDIR)$(BINDIR)/$(APPNAME)
	rm -f $(DESTDIR)$(DATADIR)/applications/mdview.desktop
	rm -f $(DESTDIR)$(DATADIR)/icons/hicolor/scalable/apps/mdview.svg
