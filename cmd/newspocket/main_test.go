package main

import "testing"

func TestDeliveryExitCode(t *testing.T) {
	cases := []struct {
		testMode, dispatchedAny bool
		want                    int
	}{
		{false, false, 1}, // 生产模式全部失败/无渠道：非零退出
		{false, true, 0},  // 生产模式至少一渠道成功
		{true, false, 0},  // 测试模式不外发，不算失败
		{true, true, 0},
	}
	for _, tc := range cases {
		if got := deliveryExitCode(tc.testMode, tc.dispatchedAny); got != tc.want {
			t.Errorf("deliveryExitCode(%v, %v) = %d, want %d", tc.testMode, tc.dispatchedAny, got, tc.want)
		}
	}
}
