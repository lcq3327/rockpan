//go:build !windows

package main

func acquireSingleInstance(_ string, _ bool) (release func(), alreadyRunning bool, err error) {
	return func() {}, false, nil
}
