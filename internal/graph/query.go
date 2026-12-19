package graph

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// EvidenceSnippetLen matches the upstream evidence truncation length.
const EvidenceSnippetLen = 140

// Graph is the in-memory graph index loaded from nodes.jsonl/edges.jsonl.
// The upstream query tool reads graph.sqlite; the Go port queries the
// JSONL artifacts directly, so no SQLite writer is needed.
type Graph struct {
	Nodes     map[string]*Node
	NodeOrder []string
	Edges     []*Edge
}

// LoadGraph reads nodes.jsonl and edges.jsonl from a graph directory.
func LoadGraph(dir string) (*Graph, error) {
	nodesPath := filepath.Join(dir, "nodes.jsonl")
	if _, err := os.Stat(nodesPath); err != nil {
		return nil, fmt.Errorf("graph index not found at %s. Run `llm-wiki graph extract` first", dir)
	}
	g := &Graph{Nodes: map[string]*Node{}}
	if err := readJSONL(nodesPath, func(line []byte) error {
		var node Node
		if err := json.Unmarshal(line, &node); err != nil {
			return err
		}
		g.Nodes[node.ID] = &node
		g.NodeOrder = append(g.NodeOrder, node.ID)
		return nil
	}); err != nil {
		return nil, err
	}
	edgesPath := filepath.Join(dir, "edges.jsonl")
	if _, err := os.Stat(edgesPath); err == nil {
		if err := readJSONL(edgesPath, func(line []byte) error {
			var edge Edge
			if err := json.Unmarshal(line, &edge); err != nil {
				return err
			}
			g.Edges = append(g.Edges, &edge)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	sort.Strings(g.NodeOrder)
	return g, nil
}

func readJSONL(path string, handle func([]byte) error) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 1024*1024), 16*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if err := handle([]byte(line)); err != nil {
			return err
		}
	}
	return scanner.Err()
}

// FetchNode returns a node by id.
func (g *Graph) FetchNode(id string) *Node {
	return g.Nodes[id]
}

// EdgesFrom returns the outbound edges of a node, optionally filtered by
// predicate, ordered by (predicate, object).
func (g *Graph) EdgesFrom(subject, predicate string) []*Edge {
	var out []*Edge
	for _, edge := range g.Edges {
		if edge.Subject == subject && (predicate == "" || edge.Predicate == predicate) {
			out = append(out, edge)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Predicate != out[j].Predicate {
			return out[i].Predicate < out[j].Predicate
		}
		return out[i].Object < out[j].Object
	})
	return out
}

// EdgesTo returns the inbound edges of a node, optionally filtered by
// predicate, ordered by (predicate, subject).
func (g *Graph) EdgesTo(object, predicate string) []*Edge {
	var out []*Edge
	for _, edge := range g.Edges {
		if edge.Object == object && (predicate == "" || edge.Predicate == predicate) {
			out = append(out, edge)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Predicate != out[j].Predicate {
			return out[i].Predicate < out[j].Predicate
		}
		return out[i].Subject < out[j].Subject
	})
	return out
}

// QueryParams carries the graph query options.
type QueryParams struct {
	Node      string
	Subject   string
	From      string
	To        string
	Predicate string
	MaxDepth  int
}

// Neighbor is one neighbor with its inbound and outbound edges.
type Neighbor struct {
	NodeID string  `json:"node_id"`
	Out    []*Edge `json:"out"`
	In     []*Edge `json:"in"`
	Title  string  `json:"title"`
	Path   string  `json:"path"`
}

// NeighborsResult is the neighbors query result.
type NeighborsResult struct {
	Node      *Node      `json:"node"`
	Neighbors []Neighbor `json:"neighbors"`
}

// EdgesResult is the edges query result.
type EdgesResult struct {
	Subject   string  `json:"subject"`
	Predicate string  `json:"predicate"`
	Edges     []*Edge `json:"edges"`
}

// FactsResult is the facts query result.
type FactsResult struct {
	Node     *Node   `json:"node"`
	Outbound []*Edge `json:"outbound"`
	Inbound  []*Edge `json:"inbound"`
}

// PathResult is the shortest-path query result.
type PathResult struct {
	From      string   `json:"from"`
	To        string   `json:"to"`
	PathNodes []string `json:"path_nodes"`
	PathEdges []*Edge  `json:"path_edges"`
}

// Neighbors lists the nodes one hop away from node.
func (g *Graph) Neighbors(nodeID string) (*NeighborsResult, error) {
	node := g.FetchNode(nodeID)
	if node == nil {
		return nil, fmt.Errorf("node not found: %s", nodeID)
	}
	outEdges := g.EdgesFrom(nodeID, "")
	inEdges := g.EdgesTo(nodeID, "")
	neighbors := map[string]*Neighbor{}
	var order []string
	add := func(id string) *Neighbor {
		if n, ok := neighbors[id]; ok {
			return n
		}
		n := &Neighbor{NodeID: id, Out: []*Edge{}, In: []*Edge{}}
		neighbors[id] = n
		order = append(order, id)
		return n
	}
	for _, edge := range outEdges {
		add(edge.Object).Out = append(add(edge.Object).Out, edge)
	}
	for _, edge := range inEdges {
		add(edge.Subject).In = append(add(edge.Subject).In, edge)
	}
	list := make([]Neighbor, 0, len(order))
	for _, id := range order {
		neighbor := neighbors[id]
		if target := g.FetchNode(id); target != nil {
			neighbor.Title = target.Title
			neighbor.Path = target.Path
		} else {
			neighbor.Title = id
		}
		list = append(list, *neighbor)
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].NodeID < list[j].NodeID })
	return &NeighborsResult{Node: node, Neighbors: list}, nil
}

// SubjectEdges lists the outbound edges of a subject.
func (g *Graph) SubjectEdges(subject, predicate string) *EdgesResult {
	return &EdgesResult{Subject: subject, Predicate: predicate, Edges: g.EdgesFrom(subject, predicate)}
}

// Facts lists the outbound and inbound edges of a node.
func (g *Graph) Facts(about string) (*FactsResult, error) {
	node := g.FetchNode(about)
	if node == nil {
		return nil, fmt.Errorf("node not found: %s", about)
	}
	return &FactsResult{Node: node, Outbound: g.EdgesFrom(about, ""), Inbound: g.EdgesTo(about, "")}, nil
}

// Path finds the shortest directed path with BFS, up to maxDepth hops.
func (g *Graph) Path(from, to string, maxDepth int) (*PathResult, error) {
	if g.FetchNode(from) == nil {
		return nil, fmt.Errorf("from-node not found: %s", from)
	}
	if g.FetchNode(to) == nil {
		return nil, fmt.Errorf("to-node not found: %s", to)
	}
	if maxDepth <= 0 {
		maxDepth = 6
	}
	type state struct {
		node  string
		nodes []string
		edges []*Edge
	}
	queue := []state{{from, []string{from}, nil}}
	visited := map[string]bool{from: true}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current.node == to {
			return &PathResult{From: from, To: to, PathNodes: current.nodes, PathEdges: current.edges}, nil
		}
		if len(current.nodes)-1 >= maxDepth {
			continue
		}
		for _, edge := range g.EdgesFrom(current.node, "") {
			if visited[edge.Object] {
				continue
			}
			visited[edge.Object] = true
			nodes := append([]string{}, current.nodes...)
			nodes = append(nodes, edge.Object)
			edges := append([]*Edge{}, current.edges...)
			edges = append(edges, edge)
			queue = append(queue, state{edge.Object, nodes, edges})
		}
	}
	return &PathResult{From: from, To: to, PathNodes: []string{}, PathEdges: []*Edge{}}, nil
}

// truncateEvidence shortens an evidence quote like the upstream helper.
func truncateEvidence(text string) string {
	if text == "" {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= EvidenceSnippetLen {
		return text
	}
	cut := strings.TrimRight(string(runes[:EvidenceSnippetLen-1]), " \t\n")
	return cut + "…"
}

// renderEdgeRow renders one edge the way wiki_graph_query.py does.
func renderEdgeRow(edge *Edge) string {
	confidence := orDash(edge.Confidence)
	status := orDash(edge.Status)
	source := orDash(edge.Source)
	pieces := []string{
		fmt.Sprintf("  %s --[%s]--> %s", edge.Subject, edge.Predicate, edge.Object),
		fmt.Sprintf("      via %s  conf=%s  status=%s", source, confidence, status),
	}
	if edge.Evidence != "" {
		pieces = append(pieces, fmt.Sprintf("      evidence: %s", truncateEvidence(edge.Evidence)))
	}
	pieces = append(pieces, fmt.Sprintf("      (page: %s)", edge.Page))
	return strings.Join(pieces, "\n")
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

// RenderQuery renders a query result as text.
func RenderQuery(op string, result any) string {
	var b strings.Builder
	switch r := result.(type) {
	case *NeighborsResult:
		node := r.Node
		fmt.Fprintf(&b, "Node: %s  (%s)  %s  [%s]\n", node.ID, node.Title, node.NodeType, node.Path)
		fmt.Fprintf(&b, "Neighbors: %d\n", len(r.Neighbors))
		for _, neighbor := range r.Neighbors {
			b.WriteString("\n")
			fmt.Fprintf(&b, "  → %s  (%s)\n", neighbor.NodeID, neighbor.Title)
			for _, edge := range neighbor.Out {
				fmt.Fprintf(&b, "      out  [%s]  conf=%s  src=%s\n", edge.Predicate, orDash(edge.Confidence), orDash(edge.Source))
			}
			for _, edge := range neighbor.In {
				fmt.Fprintf(&b, "      in   [%s]  from %s  src=%s\n", edge.Predicate, edge.Subject, orDash(edge.Source))
			}
		}
	case *EdgesResult:
		predicate := ""
		if r.Predicate != "" {
			predicate = fmt.Sprintf(" with predicate %s", r.Predicate)
		}
		fmt.Fprintf(&b, "Edges from %s%s\n", r.Subject, predicate)
		for _, edge := range r.Edges {
			b.WriteString("\n")
			b.WriteString(renderEdgeRow(edge) + "\n")
		}
	case *FactsResult:
		node := r.Node
		fmt.Fprintf(&b, "Facts about %s  (%s)  [%s]\n", node.ID, node.Title, node.Path)
		b.WriteString("\n")
		fmt.Fprintf(&b, "Outbound (%d):\n", len(r.Outbound))
		for _, edge := range r.Outbound {
			b.WriteString(renderEdgeRow(edge) + "\n")
		}
		b.WriteString("\n")
		fmt.Fprintf(&b, "Inbound (%d):\n", len(r.Inbound))
		for _, edge := range r.Inbound {
			b.WriteString(renderEdgeRow(edge) + "\n")
		}
	case *PathResult:
		if len(r.PathNodes) == 0 {
			fmt.Fprintf(&b, "No path found from %s to %s within depth limit.\n", r.From, r.To)
		} else {
			fmt.Fprintf(&b, "Path from %s to %s (%d hops):\n", r.From, r.To, len(r.PathEdges))
			for _, edge := range r.PathEdges {
				b.WriteString("\n")
				b.WriteString(renderEdgeRow(edge) + "\n")
			}
		}
	}
	return b.String()
}

// RunQuery executes one graph query operation and returns the result for
// JSON or text rendering.
func RunQuery(g *Graph, op string, params QueryParams) (any, error) {
	switch op {
	case "neighbors":
		return g.Neighbors(params.Node)
	case "edges":
		return g.SubjectEdges(params.Subject, params.Predicate), nil
	case "facts":
		return g.Facts(params.Node)
	case "path":
		return g.Path(params.From, params.To, params.MaxDepth)
	default:
		return nil, fmt.Errorf("unknown graph query: %s", op)
	}
}

// QueryCommand loads the graph and runs one query (wiki_graph_query.py).
func QueryCommand(wikiRoot, indexDir string, op string, params QueryParams, jsonOut bool, out, errOut io.Writer) error {
	if indexDir == "" {
		indexDir = filepath.Join(wikiRoot, "graph")
	}
	g, err := LoadGraph(indexDir)
	if err != nil {
		fmt.Fprintln(errOut, err.Error())
		return err
	}
	result, err := RunQuery(g, op, params)
	if err != nil {
		fmt.Fprintln(errOut, err.Error())
		return err
	}
	if jsonOut {
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return err
		}
		out.Write(data)
		out.Write([]byte("\n"))
		return nil
	}
	fmt.Fprint(out, RenderQuery(op, result))
	return nil
}
