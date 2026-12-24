package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Acceptance tests run against a real organization and are gated by TF_ACC (and by CUBE_API_TOKEN):
//
//	TF_ACC=1 CUBE_API_TOKEN=... go test ./internal/provider -run TestAccStreamLibrary -timeout 60m
//
// Never point them at production: use a test organization. They create libraries, which provision storage
// and a CDN zone, and delete them at the end.

func accStreamLibrary(name, protection string, extra string) string {
	return fmt.Sprintf(`
resource "cubepath_stream_library" "test" {
  name       = %q
  protection = %q
%s}
`, name, protection, extra)
}

func TestAccStreamLibrary_lifecycle(t *testing.T) {
	if os.Getenv("CUBE_API_TOKEN") == "" {
		t.Skip("CUBE_API_TOKEN is not set")
	}
	name := "tf-acc-" + fmt.Sprint(os.Getpid())
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testFactories(),
		Steps: []resource.TestStep{
			{
				Config: accStreamLibrary(name, "signed", `  resolutions     = [480, 720]
  allowed_domains = ["example.com"]
  player = {
    color = "#1a73e8"
  }
`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("cubepath_stream_library.test", "status", "active"),
					resource.TestCheckResourceAttr("cubepath_stream_library.test", "protection", "signed"),
					resource.TestCheckResourceAttr("cubepath_stream_library.test", "resolutions.#", "2"),
					resource.TestCheckResourceAttr("cubepath_stream_library.test", "allowed_domains.#", "1"),
					resource.TestCheckResourceAttr("cubepath_stream_library.test", "player.color", "#1a73e8"),
					resource.TestCheckResourceAttrSet("cubepath_stream_library.test", "delivery_host"),
					resource.TestCheckResourceAttrSet("cubepath_stream_library.test", "embed_base_url"),
				),
			},
			{
				// In place: no new library
				Config: accStreamLibrary(name+"-b", "public", `  resolutions     = [720, 1080]
  allowed_domains = []
`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("cubepath_stream_library.test", "protection", "public"),
					resource.TestCheckResourceAttr("cubepath_stream_library.test", "allowed_domains.#", "0"),
					resource.TestCheckNoResourceAttr("cubepath_stream_library.test", "player.color"),
				),
			},
			{
				ResourceName:      "cubepath_stream_library.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: accStreamLibrary(name+"-b", "public", `  resolutions     = [720, 1080]
  allowed_domains = []
`) + `
data "cubepath_stream_library" "by_name" {
  name = cubepath_stream_library.test.name
}

data "cubepath_stream_libraries" "all" {}
`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("data.cubepath_stream_library.by_name", "uuid", "cubepath_stream_library.test", "id"),
					resource.TestCheckResourceAttrSet("data.cubepath_stream_libraries.all", "libraries.#"),
				),
			},
		},
	})
}
