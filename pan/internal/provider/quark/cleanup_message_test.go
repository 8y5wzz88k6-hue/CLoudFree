package quark

import "testing"

func TestAlreadyRemoved(t *testing.T) {
	if !isGone(apiErr(&apiResp{Code: 23004, Message: "[文件已经删除,请稍后重试]"}, "删除临时文件")) || isGone(apiErr(&apiResp{Code: 31001, Message: "登录失效"}, "删除临时文件")) {
		t.Fatal("unexpected cleanup classification")
	}
}
