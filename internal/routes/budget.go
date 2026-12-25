package routes

import "go.yaml.in/yaml/v3"

const (
	RequestBudget = 256 << 20
	valueCost     = 512
	rawByteCost   = 2
)

type Budget struct {
	left int64
	full bool
}

const smallFile = 64 << 10

func NewBudget() *Budget { return &Budget{left: RequestBudget} }

func NewBudgetOf(n int64) *Budget { return &Budget{left: n} }

func (b *Budget) Left() int64 { return b.left }

func (b *Budget) spend(n int) {
	b.left -= int64(n)
	if b.left < 0 {
		stop(whyBudget)
	}
}

func (b *Budget) take(n int64) bool {
	b.left -= n
	return b.left >= 0
}

func (b *Budget) valueRoom() int {
	if b.left <= 0 {
		return 0
	}
	return int(b.left / valueCost)
}

func (b *Budget) chargeNodes(src string) (int, bool) {
	n, _ := yaml.CountNodes([]byte(src), b.valueRoom())
	return n, b.take(int64(n) * valueCost)
}

func ChargeText(b *Budget, n int) bool { return b.take(int64(rawByteCost) * int64(n)) }

func ChargeYAML(b *Budget, src string) (int, bool) {
	if !b.take(int64(rawByteCost) * int64(len(src))) {
		return 0, false
	}
	return b.chargeNodes(src)
}

func ChargeValues(b *Budget, n int) bool { return b.take(int64(n) * valueCost) }

func ValueRoom(b *Budget) int { return b.valueRoom() }

func countedDocument(b *Budget, src string) (*yaml.Node, int, bool) {
	n, ok := b.chargeNodes(src)
	if !ok {
		stop(whyBudget)
	}
	doc, ok := singleDocument(src)
	return doc, n, ok
}

func orNew(b *Budget) *Budget {
	if b == nil {
		return NewBudget()
	}
	return b
}
