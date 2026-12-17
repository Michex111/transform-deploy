//! Which part of an image reference is the tag, and when there is none.
use transform_agent::docker::split_image;

#[test]
fn tags_are_split_off() {
    assert_eq!(split_image("nginx:1.27"), ("nginx", Some("1.27")));
    assert_eq!(split_image("team/app:v2"), ("team/app", Some("v2")));
}

#[test]
fn no_tag_means_latest() {
    assert_eq!(split_image("nginx"), ("nginx", Some("latest")));
    assert_eq!(split_image("team/app"), ("team/app", Some("latest")));
}

#[test]
fn a_registry_port_is_not_a_tag() {
    assert_eq!(split_image("registry.example.com:5000/team/app"), ("registry.example.com:5000/team/app", Some("latest")));
    assert_eq!(split_image("registry.example.com:5000/team/app:v1"), ("registry.example.com:5000/team/app", Some("v1")));
    assert_eq!(split_image("127.0.0.1:20000/a"), ("127.0.0.1:20000/a", Some("latest")));
}

#[test]
fn a_digest_pins_the_image_and_takes_no_tag() {
    let d = "sha256:cfcbcbbccda2d680d4cc879003fbf741eb9d6986bae5581c4cb54928b10cfb7d";
    for repo in ["nginx", "team/app", "localhost:33034/org/service", "registry.example.com:5000/team/app"] {
        let image = format!("{repo}@{d}");
        assert_eq!(split_image(&image), (image.as_str(), None), "{image}");
    }
    // A tag next to a digest is still pinned by the digest.
    let image = format!("team/app:v1@{d}");
    assert_eq!(split_image(&image), (image.as_str(), None));
}
