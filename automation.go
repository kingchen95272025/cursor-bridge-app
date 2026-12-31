package main

// The automation plugin is compiled in for debug builds (mygo build -debug) so
// end-to-end tests can drive the running app over MYGO_AUTOMATION; release
// builds substitute the no-op stub automatically (build tag mygo_noinspector).
import _ "github.com/egoist/mygo/plugins/automation"
