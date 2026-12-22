package special

import (
	"math"
	"testing"
)

func near(t *testing.T, name string, got, want, tolerance float64) {
	t.Helper()
	if !(math.Abs(got-want) <= tolerance*math.Abs(want)) {
		t.Errorf("%s = %.17g, want %.17g", name, got, want)
	}
}

func TestClosedForms(t *testing.T) {
	// P(1,x) = 1 - e^-x, and P(a,x) for large a takes the other branches.
	for _, x := range []float64{0.1, 1, 3, 20} {
		near(t, "GammaQ(1,x)", GammaQ(1, x), math.Exp(-x), 1e-13)
		// I_x(1,b) = 1 - (1-x)^b
		near(t, "BetaI(1,5,x)", BetaI(1, 5, x/21), 1-math.Pow(1-x/21, 5), 1e-13)
	}
	near(t, "GammaP+GammaQ", GammaP(50, 47)+GammaQ(50, 47), 1, 1e-15)
	// Cauchy: Student's t with one degree of freedom.
	near(t, "TTails", TTails(1, 1), 0.5, 1e-14)
	// Half integer orders of K are elementary; whole ones are checked against
	// DLMF 10.28.2, I0(x)K1(x) + I1(x)K0(x) = 1/x.
	none := func() {}
	for _, x := range []float64{0.001, 0.5, 2, 10, 100, 600} {
		w := BesselI(x, 0, none)*BesselK(x, 1, none) + BesselI(x, 1, none)*BesselK(x, 0, none)
		near(t, "Wronskian", w, 1/x, 1e-13)
	}
}

func TestInverses(t *testing.T) {
	for _, p := range []float64{1e-12, 0.001, 0.3, 0.5, 0.7, 0.999} {
		near(t, "NormalCDF(NormalInv)", NormalCDF(NormalInv(p)), p, 1e-13)
		near(t, "GammaPInv", GammaP(3.5, GammaPInv(3.5, p)), p, 1e-11)
		near(t, "GammaQInv", GammaQ(3.5, GammaQInv(3.5, p)), p, 1e-11)
		near(t, "BetaInv", BetaI(2, 7, BetaInv(2, 7, p)), p, 1e-11)
		near(t, "TTailsInv", TTails(TTailsInv(p, 9), 9), p, 1e-11)
		_, upper := FCDF(D(FUpperInv(p, 4, 12)), 4, 12)
		near(t, "FUpperInv", upper, p, 1e-11)
		lower, _ := FCDF(D(FLowerInv(p, 4, 12)), 4, 12)
		near(t, "FLowerInv", lower, p, 1e-11)
	}
}

// The saddle point forms agree with the sums they stand for.
func TestDiscrete(t *testing.T) {
	for _, n := range []float64{20, 5000} {
		sum := 0.0
		for k := 0.0; k <= 12; k++ {
			sum += Binomial(k, n, 0.002).Hi
		}
		near(t, "BinomialCDF", BinomialCDF(12, n, 0.002), sum, 1e-12)
	}
	sum := 0.0
	for k := 0.0; k <= 40; k++ {
		sum += Poisson(k, 30)
	}
	near(t, "PoissonCDF", PoissonCDF(40, 30), sum, 1e-12)
}

// The distribution is whole at the largest degrees of freedom Excel takes.
func TestLargeShape(t *testing.T) {
	// P(a,a) = 1/2 + 1/(3 sqrt(2 pi a)) + ... (DLMF 8.11.12).
	a := 5e9
	near(t, "GammaP(a,a)", GammaP(a, a), 0.5+1/(3*math.Sqrt(2*math.Pi*a)), 1e-9)
}

// Values from a computation at 50 digits, which the double-double forms must
// reach to the last bit or the one beside it.
func TestPrecision(t *testing.T) {
	near(t, "BetaI(2.5, 4, 0.3)", BetaI(2.5, 4, 0.3), 0.3521975859067672, 0x1p-52)
	near(t, "BetaI(1000, 1000, 0.5)", BetaI(1000, 1000, 0.5), 0.5, 0x1p-52)
	near(t, "GammaQ(5.35, 9.15)", GammaQ(5.35, 9.15), 0.0667121648983043, 0x1p-52)
	near(t, "GammaP(9, 0.05)", GammaP(9, 0.05), 5.145507386761035e-18, 0x1p-52)
	near(t, "TTails(2, 1000)", TTails(2, 1000), 0.04577034649325164, 0x1p-52)
	near(t, "TDensity(10, 1e11)", TDensity(10, 1e11), 7.694598815204851e-23, 0x1p-52)
	near(t, "NormalCDF(-3.5)", NormalCDF(-3.5), 0.00023262907903552504, 0x1p-52)
	near(t, "Poisson(60, 0.5)", Poisson(60, 0.5), 6.322344693288229e-101, 0x1p-52)
	near(t, "Binomial(30, 100, 0.25).Hi", Binomial(30, 100, 0.25).Hi, 0.045753807610486724, 0x1p-52)
	near(t, "Lgamma(D(0.3)).Hi", Lgamma(D(0.3)).Hi, 1.0957979948180756, 0x1p-52)
}
