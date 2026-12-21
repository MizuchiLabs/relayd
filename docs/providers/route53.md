# AWS Route53

```env
RELAYD_PROVIDER_R53_TYPE=route53
RELAYD_PROVIDER_R53_ZONE_ID=your-zone-id # Optional, looked up by name if unset
RELAYD_PROVIDER_R53_ZONES=example.com
```

- **Scope**: `public`
- **Requires**: AWS credentials with the IAM policy below.
- **Zone ID**: `ZONE_ID` applies to every zone of the provider, so only set it when `ZONES` has a single zone. Always set it if you have a public and a private hosted zone with the same name, otherwise `relayd` may write to the wrong one.

### Authentication

The Route53 provider automatically loads AWS credentials from standard environment variables, the default AWS configuration files (`~/.aws/credentials`), or the IAM role if running on AWS EC2/ECS/EKS.

**Using Environment Variables:**

```env
AWS_ACCESS_KEY_ID=AKIAIOSFODNN7EXAMPLE
AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY
AWS_REGION=us-east-1
# AWS_PROFILE=my-profile (Optional, if using shared credentials file)
```

**Required IAM Policy** (the second statement is only needed without `ZONE_ID`)**:**

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["route53:ChangeResourceRecordSets", "route53:ListResourceRecordSets"],
      "Resource": "arn:aws:route53:::hostedzone/your-zone-id"
    },
    {
      "Effect": "Allow",
      "Action": "route53:ListHostedZonesByName",
      "Resource": "*"
    }
  ]
}
```
