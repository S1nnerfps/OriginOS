package proc

// Dependencies[i] names every process that could satisfy waiter i. Any
// single peer can make progress. Zero also represents unknown/external waits.
// Slot bits are valid only during one serialized scheduler snapshot.
type Dependencies [MaxProcs]uint16

// Closed returns the greatest set whose members all wait exclusively on
// members of the same set. A cycle with an outside producer is not enough.
func (d *Dependencies) Closed() uint16 {
	var blocked uint16
	for i, peers := range d {
		if peers != 0 {
			blocked |= 1 << i
		}
	}
	for {
		old := blocked
		for i, peers := range d {
			if peers&^blocked != 0 {
				blocked &^= 1 << i
			}
		}
		if old == blocked {
			return blocked
		}
	}
}
