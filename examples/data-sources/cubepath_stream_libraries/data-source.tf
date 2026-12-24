data "cubepath_stream_libraries" "all" {}

output "library_names" {
  value = [for l in data.cubepath_stream_libraries.all.libraries : l.name]
}
