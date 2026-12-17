package pan123

import "testing"

func TestMissingTempMessage(t *testing.T) {
	if !missingTempMessage("文件不存在") || !missingTempMessage("文件已经删除") || missingTempMessage("无权访问") || missingTempMessage("目标文件夹不存在") {
		t.Fatal("unexpected cleanup classification")
	}
}
