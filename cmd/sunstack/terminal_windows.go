package main

import "os"

func onResize() chan os.Signal { return make(chan os.Signal) }
func dropInput(int)            {}
