// Command rexsdk installs the Lua module that rex-sdk-go needs.
//
//	rexsdk install [-dir DIR]   write rexsdk.lua next to init.lua
//	rexsdk lua                  print the module
package main

import (
	"flag"
	"fmt"
	"os"

	rex "github.com/kazz187/rex-sdk-go"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "install":
		fs := flag.NewFlagSet("install", flag.ExitOnError)
		dir := fs.String("dir", "", "directory of init.lua (default: Rex's config directory)")
		fs.Parse(os.Args[2:])
		path, err := rex.Install(*dir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "rexsdk:", err)
			os.Exit(1)
		}
		fmt.Printf("Wrote %s\n\nIf init.lua doesn't load it yet, add this line to init.lua:\n\n    require(\"rexsdk\")\n\nA program with actions takes one more line, such as:\n\n    require(\"rexsdk\").app(\"~/go/bin/myapp\")\n\nThen run: rex config reload\n", path)
	case "lua":
		fmt.Print(rex.LuaModule())
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: rexsdk install [-dir DIR] | rexsdk lua")
	os.Exit(2)
}
