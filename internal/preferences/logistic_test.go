package preferences

import (
	"math"
	"testing"
)

func TestFitLogisticFindsTheSeparatingFeature(t *testing.T) {
	var examples [][]float64
	var positive []bool
	for i := range 200 {
		examples = append(examples, []float64{float64(i % 10), 7, float64(i % 3)})
		positive = append(positive, i%10 >= 5)
	}
	weights, intercept := fitLogistic(examples, positive, 1, 25)
	chance := func(x float64) float64 { return chanceOf(intercept + weights[0]*x + weights[1]*7 + weights[2]) }
	if chance(9) < 0.9 || chance(0) > 0.1 || math.Abs(weights[2]) > 0.3 || math.Abs(weights[1]) > 1e-9 {
		t.Fatalf("weights %v, intercept %v", weights, intercept)
	}
}
