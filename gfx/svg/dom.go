package svg

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

const (
	maxXMLDepth = 128
	maxXMLNodes = 100000
)

type xmlDoc struct {
	root *xmlNode
	ids  map[string]*xmlNode
}

type xmlNode struct {
	name     string
	id       string
	classes  []string
	attrs    map[string]string
	props    []cssDecl
	custom   map[string]string
	resolved map[string]string
	own      map[string]bool
	parent   *xmlNode
	children []*xmlNode
	text     string
}

func (n *xmlNode) attr(key string) (string, bool) {
	if n == nil || len(n.attrs) == 0 {
		return "", false
	}
	v, ok := n.attrs[key]
	return v, ok
}

func (n *xmlNode) href() (string, bool) {
	if v, ok := n.attr("href"); ok && v != "" {
		return v, true
	}
	if v, ok := n.attr("xlink:href"); ok && v != "" {
		return v, true
	}
	return "", false
}

func parseXML(data []byte) (*xmlDoc, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	dec.Entity = xml.HTMLEntity

	doc := &xmlDoc{
		ids: make(map[string]*xmlNode, 16),
	}
	var stack []*xmlNode
	nodeCount := 0

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("svg xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			nodeCount++
			if nodeCount > maxXMLNodes {
				return nil, fmt.Errorf("svg xml: node limit %d exceeded", maxXMLNodes)
			}
			if len(stack) >= maxXMLDepth {
				return nil, fmt.Errorf("svg xml: depth limit %d exceeded", maxXMLDepth)
			}
			name := strings.ToLower(t.Name.Local)
			n := &xmlNode{
				name: name,
			}
			if len(t.Attr) > 0 {
				n.attrs = make(map[string]string, len(t.Attr))
				for _, a := range t.Attr {
					k := strings.ToLower(a.Name.Local)
					// Preserve xlink:href if space-prefixed in XML namespace.
					if (a.Name.Space == "http://www.w3.org/1999/xlink" || strings.EqualFold(a.Name.Space, "xlink")) && k == "href" {
						n.attrs["xlink:href"] = a.Value
						if _, exists := n.attrs["href"]; !exists {
							n.attrs["href"] = a.Value
						}
						continue
					}
					n.attrs[k] = a.Value
					if k == "id" && n.id == "" {
						n.id = strings.TrimSpace(a.Value)
					} else if k == "class" {
						n.classes = strings.Fields(a.Value)
					}
				}
			}
			if n.id != "" {
				if _, exists := doc.ids[n.id]; !exists {
					doc.ids[n.id] = n
				}
			}
			if len(stack) > 0 {
				p := stack[len(stack)-1]
				n.parent = p
				p.children = append(p.children, n)
			} else if doc.root == nil {
				doc.root = n
			}
			stack = append(stack, n)

		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}

		case xml.CharData:
			if len(stack) == 0 {
				continue
			}
			parent := stack[len(stack)-1]
			s := string(t)
			if len(parent.children) > 0 && parent.children[len(parent.children)-1].name == "#text" {
				parent.children[len(parent.children)-1].text += s
			} else {
				parent.children = append(parent.children, &xmlNode{
					name:   "#text",
					parent: parent,
					text:   s,
				})
			}
		}
	}

	if doc.root == nil || doc.root.name != "svg" {
		return nil, fmt.Errorf("svg xml: missing root <svg> element")
	}
	return doc, nil
}
