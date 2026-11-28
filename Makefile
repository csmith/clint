.PHONY: build clean

build:
	go build -trimpath -o clint .

clean:
	rm -f clint
