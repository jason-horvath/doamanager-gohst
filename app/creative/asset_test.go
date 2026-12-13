package creative

import "testing"

func TestSourceAssetsPreserveTIFFAndExtensionlessDocuments(t *testing.T) {
	for _, v := range []string{"documents/creative/source.tif", "../documents/creative/old-artwork", "DOA/documents/creative/source.zip", "https://doamanager.com/documents/creative/image"} {
		if SourceAssetKey(v) == "" {
			t.Fatal("lost valid source file", v)
		}
	}
	for _, v := range []string{"../.env", "documents/../../.env", "https://outside.example/documents/source.pdf", "documents/%2e%2e/.env", "documents/.secret", "//outside.example/documents/x"} {
		if SourceAssetKey(v) != "" {
			t.Fatal("unsafe source key accepted", v)
		}
	}
}
