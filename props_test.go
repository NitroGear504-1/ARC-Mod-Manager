// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"testing"
)

func classMap(t *testing.T) map[uint32]*Class {
	m := map[uint32]*Class{}
	for _, f := range games(t) {
		p, _ := OpenPackage(f)
		for _, o := range p.Objects {
			if o.Kind() == kClasses {
				b, _ := p.Read(o)
				c, err := parseClasses(b)
				if err != nil {
					t.Fatal(o.Name, err)
				}
				for i := range c {
					learn(c[i].Name)
					m[c[i].Hash] = &c[i]
				}
			}
		}
	}
	return m
}

// Every value written back as it was read gives the same object.
func TestProps(t *testing.T) {
	cl := classMap(t)
	count, grown := map[string]int{}, 0
	for _, f := range games(t) {
		p, _ := OpenPackage(f)
		for _, o := range p.Objects {
			b, err := p.Read(o)
			if err != nil {
				t.Fatal(err)
			}
			var l []Prop
			switch o.Kind() {
			case kClasses:
				l, err = classProps(b)
			case kEntities:
				l, err = entityProps(b, cl)
			case kRegistry:
				l, err = registryProps(b)
			case kMaterial:
				l, err = materialProps(b, nil)
			case kStrings:
				l, err = stringProps(b)
				if x, _ := parseStrings(b); len(x) > 0 && !bytes.Equal(buildStrings(b, x), b) {
					t.Error("strings", o.Name)
				}
			case kScript:
				s, path, e := scriptText(b)
				err = e
				if c, e := setScript(b, s); e != nil || !bytes.Equal(c, b) || path == "" {
					t.Error("script", o.Name, len(b), len(c))
				}
			}
			if err != nil {
				t.Fatal(p.Name, o.Name, err)
			}
			for i := range l {
				count[l[i].Type]++
				if l[i].Parent >= i {
					t.Fatal("parent", o.Name)
				}
				if l[i].Key == "" || i%5 != 0 && len(b) > 20000 || len(b) > 300000 && i%97 != 0 {
					continue
				}
				v := l[i].Value
				switch x := v.(type) {
				case int32:
					v = float64(x)
				case float32:
					v = float64(x)
				case []float32:
					a := []any{}
					for _, f := range x {
						a = append(a, float64(f))
					}
					v = a
				}
				c, err := setProp(o.Kind(), b, l, l[i].Key, v)
				if err != nil {
					t.Fatal(o.Name, l[i], err)
				}
				if !bytes.Equal(b, c) {
					if o.Kind() == kRegistry {
						// It got a value of its own.
						q, err := registryProps(c)
						if err != nil || len(q) != len(l) {
							t.Fatal(o.Name, err)
						}
						for k := range q {
							if q[k].Name != l[k].Name || !same2(q[k].Value, l[k].Value) {
								t.Fatal(o.Name, q[k], l[k])
							}
						}
						grown++
						continue
					}
					t.Errorf("%s %+v", o.Name, l[i])
				}
			}
		}
	}
	t.Log(count, grown)
}

func same2(a, b any) bool {
	x, ok := a.([]float32)
	if !ok {
		return a == b
	}
	y := b.([]float32)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}
