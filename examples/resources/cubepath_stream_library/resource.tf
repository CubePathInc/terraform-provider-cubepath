# A library of signed videos, encoded in 720p and 1080p only, that may be embedded on two sites.
# A library takes the organization's first project unless project_id says otherwise.
resource "cubepath_stream_library" "courses" {
  name        = "courses"
  protection  = "signed"
  resolutions = [720, 1080]

  allowed_domains = ["www.example.com", "learn.example.com"]

  player = {
    lang  = "en"
    color = "#1a73e8"
    controls = {
      pip      = false
      airplay  = false
      big_play = true
    }
    rates = [0.75, 1, 1.25, 1.5, 2]
  }
}

# The videos are not Terraform resources. Upload them with cubecli, the API or the MCP server, and embed each one at
# "<embed_base_url>/<video uuid>".
output "embed_base_url" {
  value = cubepath_stream_library.courses.embed_base_url
}
