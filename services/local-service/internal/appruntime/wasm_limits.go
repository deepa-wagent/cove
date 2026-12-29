package appruntime

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
)

// Package byte limits do not bound decoded sizes. In particular, a local
// declaration is run-length encoded and wazero expands it before type checking.
// Charge all modules before compiling any of them.
const (
	maxWasmFunctionLocals = 50_000
	maxWasmPackageLocals  = 1 << 20
	maxWasmSectionEntries = 1 << 19
)

type wasmBudget struct {
	locals, entries uint64
}

// Walk only section and function framing and the local declaration prefixes.
// The compiler remains responsible for instruction and type validation.
func (b *wasmBudget) checkModule(raw []byte) error {
	rest, ok := bytes.CutPrefix(raw, []byte("\x00asm\x01\x00\x00\x00"))
	if !ok {
		return errors.New("expected a version 1 module")
	}
	module := wasmBytes(rest)
	for len(module) > 0 {
		id := module[0]
		module = module[1:]
		section, ok := module.block()
		if !ok {
			return errors.New("invalid section length")
		}
		// Custom, start and data count sections do not start with a vector.
		if id == 0 || id == 8 || id == 12 {
			continue
		}
		count, ok := section.u32()
		if !ok || count > uint64(len(section)) {
			return errors.New("invalid section entry count")
		}
		b.entries += count
		if b.entries > maxWasmSectionEntries {
			return errors.New("too many WebAssembly section entries in package")
		}
		if id != 10 { // code section
			continue
		}
		for range count {
			body, ok := section.block()
			if !ok {
				return errors.New("invalid function body length")
			}
			if err := b.checkLocals(body); err != nil {
				return err
			}
		}
		if len(section) != 0 {
			return errors.New("trailing bytes in code section")
		}
	}
	return nil
}

func (b *wasmBudget) checkLocals(body wasmBytes) error {
	groups, ok := body.u32()
	if !ok || groups > uint64(len(body)/2) {
		return errors.New("invalid local declaration count")
	}
	var locals uint64
	for range groups {
		n, ok := body.u32()
		if !ok || len(body) == 0 {
			return errors.New("invalid local declaration")
		}
		locals += n
		b.locals += n
		if locals > maxWasmFunctionLocals || b.locals > maxWasmPackageLocals {
			return errors.New("too many WebAssembly locals")
		}
		kind := body[0]
		body = body[1:]
		if kind == 0x63 || kind == 0x64 {
			// Both explicit reference types include a signed LEB33 heap type.
			// Skip its encoding without interpreting its sign.
			_, width := binary.Uvarint(body)
			if width < 1 || width > 5 {
				return errors.New("invalid local reference type")
			}
			body = body[width:]
		}
	}
	return nil
}

// Read bounded unsigned LEB128 values and length-delimited slices in place.
type wasmBytes []byte

func (r *wasmBytes) u32() (uint64, bool) {
	n, width := binary.Uvarint(*r)
	if width < 1 || width > 5 || n > math.MaxUint32 {
		return 0, false
	}
	*r = (*r)[width:]
	return n, true
}

func (r *wasmBytes) block() (wasmBytes, bool) {
	n, ok := r.u32()
	if !ok || n > uint64(len(*r)) {
		return nil, false
	}
	part := (*r)[:n]
	*r = (*r)[n:]
	return part, true
}
