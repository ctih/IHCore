package engine

import "math"

// Numbers (Integer, Counter, LightLevel), transcribed from the decompiled
// IntegerResource / CounterResource / LightResource. A result outside the type's
// range (0..100 for a light level, 32 bits otherwise) is ignored.

func (r *Resource) intAction(e *Engine, method int, operand *Resource) {
	v := int64(r.value)
	var op int64
	switch method {
	case 30, 90, 100, 110, 120:
		if operand == nil {
			return
		}
		op = int64(operand.value)
	}
	switch method {
	case 10: // zero
		v = 0
	case 30: // assign operand
		v = op
	case 84: // one up
		v++
	case 87: // one down
		v--
	case 90:
		v += op
	case 100:
		v -= op
	case 110:
		if op == 0 {
			return
		}
		v /= op
	case 120:
		v *= op
	default:
		return
	}
	if v >= math.MinInt32 && v <= math.MaxInt32 {
		r.assignAndExecute(e, Value(v))
	}
}

func (r *Resource) intTest(method int, operand *Resource) bool {
	if method == 10 {
		return r.value == 0
	}
	if operand == nil {
		return false
	}
	switch method {
	case 30:
		return r.value == operand.value
	case 40:
		return r.value != operand.value
	case 50:
		return r.value > operand.value
	case 60:
		return r.value < operand.value
	case 70:
		return r.value >= operand.value
	case 80:
		return r.value <= operand.value
	}
	return false
}

func (r *Resource) intEvent(method int, operand *Resource) bool {
	changed := r.value != r.prev
	switch method {
	case 10: // reaches zero
		return changed && r.value == 0
	case 30: // changes to the operand's value
		return changed && operand != nil && r.value == operand.value
	case 150:
		return changed
	case 155:
		return true
	}
	return false
}
