# By name (or by uuid)
data "cubepath_stream_library" "courses" {
  name = "courses"
}

output "delivery_host" {
  value = data.cubepath_stream_library.courses.delivery_host
}

output "videos" {
  value = data.cubepath_stream_library.courses.video_count
}
