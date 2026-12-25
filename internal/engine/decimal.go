package engine

import "math"

// Numbers with decimals (temperature, humidity), transcribed from the decompiled
// TemperatureResource. The stock software keeps them as floating point numbers,
// here a value is in hundredths.

func (r *Resource) decimalAction(e *Engine, method int, operand *Resource) {
	if operand == nil {
		return
	}
	v, op := int64(r.value), int64(operand.value)
	scaled := operand.Kind == Decimal
	switch {
	case method == 30 && scaled: // assign operand
		v = op
	case method == 90 && scaled:
		v += op
	case method == 100 && scaled:
		v -= op
	case method == 110 && op == 0:
		return
	case method == 110 && scaled:
		v = v * 100 / op
	case method == 110:
		v /= op
	case method == 120 && scaled:
		v = v * op / 100
	case method == 120:
		v *= op
	default:
		return
	}
	if v >= math.MinInt32 && v <= math.MaxInt32 {
		r.assignAndExecute(e, Value(v))
	}
}

func (r *Resource) decimalTest(method int, operand *Resource) bool {
	return method != 10 && operand != nil && operand.Kind == Decimal && r.intTest(method, operand)
}
