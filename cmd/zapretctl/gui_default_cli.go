//go:build !gui

package main

// guiByDefault выключен в обычной консольной сборке: без аргументов
// открывается терминальное меню; окно — команда `zapretctl gui`.
const guiByDefault = false
