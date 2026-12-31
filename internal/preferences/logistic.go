package preferences

import "math"

func logOdds(rate float64) float64 {
	rate = min(max(rate, 1e-4), 1-1e-4)
	return math.Log(rate / (1 - rate))
}

func indicator(set bool) float64 {
	if set {
		return 1
	}
	return 0
}

func chanceOf(logOdds float64) float64 { return 1 / (1 + math.Exp(-logOdds)) }

// meansAndScales returns each feature's mean and standard deviation, or 1 for a
// feature that never varies.
func meansAndScales(examples [][]float64) (means, scales []float64) {
	width, count := len(examples[0]), float64(len(examples))
	means, scales = make([]float64, width), make([]float64, width)
	for _, x := range examples {
		for i, value := range x {
			means[i] += value / count
		}
	}
	for _, x := range examples {
		for i, value := range x {
			scales[i] += (value - means[i]) * (value - means[i]) / count
		}
	}
	for i := range scales {
		if scales[i] = math.Sqrt(scales[i]); scales[i] < 1e-9 {
			scales[i] = 1
		}
	}
	return means, scales
}

// fitLogistic fits ridge logistic regression by Newton's method. The ridge
// applies to standardized features and leaves the intercept free.
func fitLogistic(examples [][]float64, positive []bool, ridge float64, steps int) (weights []float64, intercept float64) {
	means, scales := meansAndScales(examples)
	width := len(means)
	fitted := make([]float64, width+1)
	row := make([]float64, width+1)
	row[width] = 1
	for range steps {
		system := make([][]float64, width+1)
		for i := range system {
			system[i] = make([]float64, width+2)
			if i < width {
				system[i][i], system[i][width+1] = ridge, -ridge*fitted[i]
			}
		}
		for n, x := range examples {
			sum := fitted[width]
			for i, value := range x {
				row[i] = (value - means[i]) / scales[i]
				sum += fitted[i] * row[i]
			}
			chance := chanceOf(sum)
			curvature, residual := max(chance*(1-chance), 1e-9), indicator(positive[n])-chance
			for i := range row {
				for j := range row {
					system[i][j] += curvature * row[i] * row[j]
				}
				system[i][width+1] += residual * row[i]
			}
		}
		for i, change := range solveLinear(system) {
			fitted[i] += change
		}
	}
	weights, intercept = make([]float64, width), fitted[width]
	for i := range weights {
		weights[i] = fitted[i] / scales[i]
		intercept -= weights[i] * means[i]
	}
	return weights, intercept
}

// solveLinear solves the system whose rows end in their right-hand side,
// by elimination without pivoting: the matrix must be positive definite.
func solveLinear(system [][]float64) []float64 {
	size := len(system)
	for i := range size {
		for j := range size {
			if j == i {
				continue
			}
			factor := system[j][i] / system[i][i]
			for k := i; k <= size; k++ {
				system[j][k] -= factor * system[i][k]
			}
		}
	}
	solution := make([]float64, size)
	for i := range solution {
		solution[i] = system[i][size] / system[i][i]
	}
	return solution
}
