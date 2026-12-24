# CubePath Stream: a video library with its delivery domain, protection, qualities, allowed sites and player look.
#
# Videos are not managed by Terraform: uploads are binary and transient. After the apply, upload them with
# cubecli, the API or the MCP server, and embed each video with "<embed_base_url>/<video uuid>".

terraform {
  required_providers {
    cubepath = {
      source  = "cubepathinc/cubepath"
      version = "~> 0.27"
    }
  }
}

provider "cubepath" {}

resource "cubepath_stream_library" "main" {
  name        = "tutorials"
  protection  = "signed"
  resolutions = [480, 720, 1080]

  allowed_domains = ["www.example.com"]

  player = {
    lang    = "auto"
    color   = "#1a73e8"
    compact = false
  }
}

output "library_uuid" {
  value = cubepath_stream_library.main.id
}

output "delivery_host" {
  value = cubepath_stream_library.main.delivery_host
}

output "embed_base_url" {
  value = cubepath_stream_library.main.embed_base_url
}
