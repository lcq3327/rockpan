//go:build !windows

package main

func acquireSingleInstance(_ string) (release func(), alreadyRunning bool, err error) {
	return func() {}, false, nil
}
